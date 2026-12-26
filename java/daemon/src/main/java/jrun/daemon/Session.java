package jrun.daemon;

import java.io.BufferedInputStream;
import java.io.DataInputStream;
import java.io.DataOutputStream;
import java.io.IOException;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.attribute.PosixFilePermissions;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HexFormat;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.TimeUnit;

/** Una app en ejecución: qué versión de cada clase tiene cargada y cómo actualizarla. */
final class Session implements AutoCloseable {
    enum Action {
        NONE, HOTSWAP, RESOURCES, RESTART
    }

    record Decision(Action action, String reason, int classes) {
    }

    /** Clase y archivo del que se lee su versión nueva. */
    record Loaded(ClassInfo info, Path file) {
    }

    final String id;
    final Path root;
    private final boolean enhanced;
    private final Path file;
    private final ServerSocket server;
    private final CompletableFuture<Socket> agent = new CompletableFuture<>();
    private Map<String, Loaded> classes;
    private Map<String, String> resources;
    Runnable onExit = () -> { };

    Session(Path root, Path dir, boolean enhanced, Map<String, Loaded> classes, Map<String, String> resources)
            throws IOException {
        this.root = root;
        this.enhanced = enhanced;
        this.classes = classes;
        this.resources = resources;
        byte[] secret = new byte[24];
        new SecureRandom().nextBytes(secret);
        String token = HexFormat.of().formatHex(secret);
        id = Hash.of(token);
        server = new ServerSocket(0, 1, InetAddress.getLoopbackAddress());
        file = Files.createTempFile(dir, "agent-", ".session",
                PosixFilePermissions.asFileAttribute(PosixFilePermissions.fromString("rw-------")));
        Files.writeString(file, server.getLocalPort() + "\n" + token + "\n");
        Thread t = new Thread(() -> accept(token), "jrun-agente");
        t.setDaemon(true);
        t.start();
    }

    Path file() {
        return file;
    }

    private void accept(String token) {
        while (!server.isClosed() && !agent.isDone()) {
            Socket s = null;
            try {
                s = server.accept();
                s.setSoTimeout(5000);
                String got = new DataInputStream(s.getInputStream()).readUTF();
                if (MessageDigest.isEqual(got.getBytes(StandardCharsets.UTF_8),
                        token.getBytes(StandardCharsets.UTF_8))) {
                    s.setTcpNoDelay(true);
                    s.setSoTimeout(20000);
                    agent.complete(s);
                } else {
                    s.close();
                }
            } catch (IOException e) {
                try {
                    if (s != null) {
                        s.close();
                    }
                } catch (IOException ignored) {
                    // Conexión ajena o rota.
                }
            }
        }
    }

    /** Compara lo que la app tiene cargado con lo recién compilado y aplica el cambio menos costoso. */
    synchronized Decision update(Map<String, Loaded> now, Map<String, String> nowResources) {
        String restart = null;
        List<Loaded> swap = new ArrayList<>();
        for (var e : now.entrySet()) {
            Loaded before = classes.get(e.getKey());
            ClassInfo after = e.getValue().info;
            if (before == null) {
                // Una clase nueva sin anotaciones la cargará la JVM cuando alguien la use.
                if (after.annotated && restart == null) {
                    restart = "clase nueva con anotaciones: " + simple(after.name);
                }
            } else if (!before.info.bytes.equals(after.bytes)) {
                swap.add(e.getValue());
                if (restart == null) {
                    restart = blocker(before.info, after);
                }
            }
        }
        for (String n : classes.keySet()) {
            if (restart == null && !now.containsKey(n) && classes.get(n).info.sig.topLevel) {
                restart = "clase eliminada: " + simple(n);
            }
        }
        boolean anyResource = false;
        Set<String> names = new LinkedHashSet<>(nowResources.keySet());
        names.addAll(resources.keySet());
        for (String r : names) {
            if (java.util.Objects.equals(resources.get(r), nowResources.get(r))) {
                continue;
            }
            anyResource = true;
            if (restart == null && !isStatic(r)) {
                restart = "cambió " + r.substring(r.indexOf('!') + 1);
            }
        }
        if (restart != null) {
            return new Decision(Action.RESTART, restart, swap.size());
        }
        if (!swap.isEmpty()) {
            String error = redefine(swap);
            if (error != null) {
                return new Decision(Action.RESTART, "la JVM rechazó el cambio: " + error, swap.size());
            }
        }
        classes = now;
        resources = nowResources;
        if (!swap.isEmpty()) {
            return new Decision(Action.HOTSWAP, "", swap.size());
        }
        return new Decision(anyResource ? Action.RESOURCES : Action.NONE, "", 0);
    }

    private String blocker(ClassInfo before, ClassInfo after) {
        String name = simple(after.name);
        if (!before.annotations.equals(after.annotations)) {
            return "cambiaron las anotaciones de " + name;
        }
        if (!enhanced && !before.shape.equals(after.shape)) {
            return "cambió la estructura de " + name + detail(before, after);
        }
        if (!before.startup.equals(after.startup)) {
            return "cambió código de arranque de " + name + " (constructor, valores iniciales, main o @Bean)";
        }
        return null;
    }

    private static String detail(ClassInfo before, ClassInfo after) {
        for (String s : after.shape) {
            if (!before.shape.contains(s)) {
                return " (" + member(s) + ")";
            }
        }
        for (String s : before.shape) {
            if (!after.shape.contains(s)) {
                return " (se quitó " + member(s) + ")";
            }
        }
        return "";
    }

    private static String member(String shape) {
        if (shape.contains("lambda$")) {
            return "expresión lambda";
        }
        if (shape.startsWith("herencia") || shape.startsWith("clases internas")) {
            return shape.startsWith("h") ? "herencia o modificadores" : "clases internas";
        }
        int end = shape.indexOf('(');
        String[] parts = (end < 0 ? shape : shape.substring(0, end)).split(" ");
        return parts[0] + " " + parts[1];
    }

    private static String simple(String internal) {
        return internal.substring(internal.lastIndexOf('/') + 1).replace('$', '.');
    }

    /** Recursos que se leen en cada petición; el resto se lee una vez al arrancar. */
    private static boolean isStatic(String key) {
        String r = key.substring(key.indexOf('!') + 1);
        return r.startsWith("static/") || r.startsWith("public/") || r.startsWith("templates/")
                || r.startsWith("META-INF/resources/");
    }

    private String redefine(List<Loaded> swap) {
        try {
            Socket s = agent.get(5, TimeUnit.SECONDS);
            java.io.ByteArrayOutputStream buffer = new java.io.ByteArrayOutputStream();
            DataOutputStream out = new DataOutputStream(buffer);
            out.writeInt(swap.size());
            for (Loaded l : swap) {
                byte[] b = Files.readAllBytes(l.file);
                out.writeUTF(l.info.name.replace('/', '.'));
                out.writeInt(b.length);
                out.write(b);
            }
            s.getOutputStream().write(buffer.toByteArray());
            s.getOutputStream().flush();
            String error = new DataInputStream(new BufferedInputStream(s.getInputStream())).readUTF();
            return error.isEmpty() ? null : error;
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            return "interrumpido";
        } catch (Exception e) {
            return "no hay conexión con la app";
        }
    }

    static Map<String, Loaded> loaded(List<ModuleBuilder.Result> modules) {
        Map<String, Loaded> all = new HashMap<>();
        for (ModuleBuilder.Result r : modules) {
            Path dir = r.module.classes();
            r.classes.forEach((n, c) -> all.putIfAbsent(n, new Loaded(c, dir.resolve(n + ".class"))));
        }
        return all;
    }

    static Map<String, String> resources(List<ModuleBuilder.Result> modules) {
        Map<String, String> all = new HashMap<>();
        for (ModuleBuilder.Result r : modules) {
            r.resourceStamps.forEach((rel, stamp) -> all.put(r.module.id + "!" + rel, stamp));
        }
        return all;
    }

    @Override
    public void close() {
        try {
            server.close();
            if (agent.isDone()) {
                agent.join().close();
            }
            Files.deleteIfExists(file);
        } catch (IOException ignored) {
            // La app ya terminó.
        }
    }
}
