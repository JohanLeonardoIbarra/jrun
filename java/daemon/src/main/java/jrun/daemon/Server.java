package jrun.daemon;

import java.io.IOException;
import java.io.UncheckedIOException;
import java.net.StandardProtocolFamily;
import java.net.UnixDomainSocketAddress;
import java.nio.ByteBuffer;
import java.nio.channels.ServerSocketChannel;
import java.nio.channels.SocketChannel;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.attribute.PosixFilePermissions;
import java.time.Duration;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.TreeSet;
import java.util.UUID;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.ThreadFactory;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;
import java.util.concurrent.atomic.AtomicInteger;

/** Atiende a los clientes por un socket Unix. Cada mensaje es una línea JSON. */
final class Server {
    private static final Duration IDLE = Duration.ofHours(1);

    private final Path socket;
    private final Path jars;
    private final String version;
    private final long started = System.currentTimeMillis();
    private final Map<String, Project> projects = new ConcurrentHashMap<>();
    private final Map<String, Session> sessions = new ConcurrentHashMap<>();
    /** Clientes `dev` que aceptan recargas pedidas desde otra terminal, por raíz de proyecto. */
    private final Map<String, Connection> attached = new ConcurrentHashMap<>();
    private final Map<String, CompletableFuture<Request>> triggers = new ConcurrentHashMap<>();
    private final AtomicInteger clients = new AtomicInteger();
    private volatile long lastUse = System.currentTimeMillis();
    private final ExecutorService compile;
    private final ExecutorService background = Executors.newSingleThreadExecutor(threads("jrun-fondo", 0));
    private final Cds cds;

    Server(Path socket, Path jars, String version) {
        this.socket = socket;
        this.jars = jars;
        this.version = version;
        // javac es recursivo: expresiones largas agotan la pila por defecto.
        compile = Executors.newFixedThreadPool(Math.max(2, Runtime.getRuntime().availableProcessors() / 2),
                threads("jrun-javac", 16L << 20));
        cds = new Cds(socket.getParent().resolveSibling("cds"), background);
    }

    private static ThreadFactory threads(String name, long stack) {
        return r -> {
            Thread t = new Thread(null, r, name, stack);
            t.setDaemon(true);
            return t;
        };
    }

    void run() throws IOException {
        try (ServerSocketChannel server = ServerSocketChannel.open(StandardProtocolFamily.UNIX)) {
            server.bind(UnixDomainSocketAddress.of(socket));
            Files.setPosixFilePermissions(socket, PosixFilePermissions.fromString("rw-------"));
            Thread idle = new Thread(this::idle, "jrun-inactividad");
            idle.setDaemon(true);
            idle.start();
            while (true) {
                SocketChannel ch = server.accept();
                clients.incrementAndGet();
                Thread t = new Thread(() -> serve(new Connection(ch)), "jrun-cliente");
                t.setDaemon(true);
                t.start();
            }
        }
    }

    private void idle() {
        long trimmed = 0;
        while (true) {
            try {
                Thread.sleep(30_000);
            } catch (InterruptedException e) {
                return;
            }
            // Tras un build grande, un minuto sin uso basta para devolver memoria al sistema.
            if (trimmed != lastUse && System.currentTimeMillis() - lastUse > 60_000) {
                trimmed = lastUse;
                System.gc();
            }
            boolean replaced = !Files.exists(socket);
            if (clients.get() == 0 && (replaced || System.currentTimeMillis() - lastUse > IDLE.toMillis())) {
                exit();
            }
        }
    }

    private void exit() {
        try {
            Files.deleteIfExists(socket);
        } catch (IOException ignored) {
            // El cliente detecta sockets muertos.
        }
        System.exit(0);
    }

    private void serve(Connection c) {
        try (c) {
            for (String line; (line = c.readLine()) != null;) {
                lastUse = System.currentTimeMillis();
                Request r = Json.GSON.fromJson(line, Request.class);
                Map<String, Object> reply = new LinkedHashMap<>();
                reply.put("type", "result");
                try {
                    reply.put("ok", true);
                    handle(r, c, reply);
                } catch (Project.NeedJdk e) {
                    reply.put("ok", false);
                    reply.put("error", e.getMessage());
                    reply.put("needJava", e.version);
                    reply.put("needJavaHome", e.home);
                } catch (JrunException e) {
                    reply.put("ok", false);
                    reply.put("error", e.getMessage());
                } catch (Exception | LinkageError | VirtualMachineError e) {
                    reply.put("ok", false);
                    if (outOfMemory(e)) {
                        reply.put("error", "el daemon se quedó sin memoria; dale más con JRUN_DAEMON_OPTS=-Xmx4g");
                    } else {
                        e.printStackTrace();
                        reply.put("error", "error interno del daemon: " + e);
                    }
                }
                c.send(reply);
                if ("shutdown".equals(r.cmd)) {
                    exit();
                }
            }
        } catch (IOException | RuntimeException e) {
            // El cliente se fue; close() limpia lo suyo.
        } finally {
            lastUse = System.currentTimeMillis();
            clients.decrementAndGet();
        }
    }

    private static boolean outOfMemory(Throwable e) {
        for (Throwable t = e; t != null; t = t.getCause()) {
            if (t instanceof OutOfMemoryError) {
                return true;
            }
        }
        return false;
    }

    private void handle(Request r, Connection c, Map<String, Object> reply) throws Exception {
        switch (r.cmd) {
            case "build" -> report(project(r).build(r, false, c::log), reply);
            case "launch" -> launch(r, c, reply);
            case "reload" -> reload(r, c, reply);
            case "close" -> close(r.session);
            case "attach" -> {
                attached.put(r.root, c);
                c.attachedRoot = r.root;
            }
            case "trigger" -> trigger(r, reply);
            case "triggered" -> {
                CompletableFuture<Request> f = triggers.remove(r.id);
                if (f != null) {
                    f.complete(r);
                }
            }
            case "forget" -> projects.remove(r.root);
            case "status" -> status(reply);
            case "shutdown" -> { }
            default -> throw new JrunException("orden desconocida: " + r.cmd);
        }
    }

    private Project project(Request r) {
        return projects.computeIfAbsent(r.root, k -> new Project(Path.of(k), compile, jars));
    }

    private static void report(Project.Build b, Map<String, Object> reply) {
        reply.put("ok", b.ok);
        reply.put("errors", b.errors);
        reply.put("warnings", b.warnings);
        reply.put("compiled", b.compiled);
        reply.put("resources", b.resources);
        reply.put("full", b.full);
        reply.put("millis", b.millis);
    }

    private void launch(Request r, Connection c, Map<String, Object> reply) throws IOException {
        Project p = project(r);
        Project.Build b = p.build(r, true, c::log);
        report(b, reply);
        if (!b.ok) {
            return;
        }
        Model.Module m = b.target;
        String home = m.javaHome != null ? m.javaHome : r.javaHome;
        int java = Launch.javaVersion(home);
        List<String> user = new ArrayList<>(m.jvmArgs);
        user.addAll(r.jvmArgs);

        Map<String, Session.Loaded> loaded = Session.loaded(b.modules);
        Map<String, String> resources = Session.resources(b.modules);
        Set<String> names = new HashSet<>();
        loaded.keySet().forEach(n -> names.add(n + ".class"));
        resources.keySet().forEach(n -> names.add(n.substring(n.indexOf('!') + 1)));
        Cds.Plan plan = cds.plan(home, java, p.classpath(m), names, user);

        List<String> args = new ArrayList<>();
        args.add("-XX:TieredStopAtLevel=1");
        args.addAll(plan.jvmArgs());
        boolean enhanced = Launch.jetbrains(home);
        Session s = new Session(Path.of(r.root), socket.getParent(), enhanced, loaded, resources);
        s.onExit = plan.onExit();
        sessions.put(s.id, s);
        c.sessions.add(s.id);
        if (r.dev) {
            args.add("-javaagent:" + jars.resolve("agent.jar") + "=" + s.file());
            if (enhanced) {
                args.add("-XX:+AllowEnhancedClassRedefinition");
            }
            if (m.springBoot()) {
                // jrun sustituye a devtools; sin caché de plantillas los cambios se ven al recargar la página.
                args.addAll(List.of("-Dspring.devtools.restart.enabled=false", "-Dspring.thymeleaf.cache=false",
                        "-Dspring.freemarker.cache=false", "-Dspring.web.resources.cache.period=0"));
            }
        }
        if (r.debugPort > 0) {
            args.add("-agentlib:jdwp=transport=dt_socket,server=y,suspend=n,address=127.0.0.1:" + r.debugPort);
        }
        args.addAll(user);
        if (java >= 9) {
            args.add("@" + Launch.argfile(Path.of(r.state), plan.classpath()));
        } else {
            args.addAll(List.of("-cp", String.join(":", plan.classpath())));
        }
        args.add(b.main);
        args.addAll(r.appArgs);
        reply.put("session", s.id);
        reply.put("java", home + "/bin/java");
        reply.put("args", args);
        reply.put("cwd", m.singleFile != null ? r.dir : m.dir);
        reply.put("main", b.main);
        reply.put("watch", p.watch(b));
    }

    private void reload(Request r, Connection c, Map<String, Object> reply) throws IOException {
        Session s = sessions.get(r.session);
        if (s == null) {
            throw new JrunException("la sesión ya no existe");
        }
        Project p = project(r);
        Project.Build b = p.build(r, true, c::log);
        report(b, reply);
        if (b.ok) {
            long t = System.nanoTime();
            Session.Decision d = s.update(Session.loaded(b.modules), Session.resources(b.modules));
            reply.put("action", d.action().name().toLowerCase(java.util.Locale.ROOT));
            reply.put("reason", d.reason());
            reply.put("classes", d.classes());
            reply.put("millis", b.millis + (System.nanoTime() - t) / 1_000_000);
            reply.put("watch", p.watch(b));
        }
    }

    private void trigger(Request r, Map<String, Object> reply) throws Exception {
        Connection c = attached.get(r.root);
        if (c == null) {
            throw new JrunException("no hay ningún 'jrun dev' activo para " + r.root);
        }
        String id = UUID.randomUUID().toString();
        CompletableFuture<Request> f = new CompletableFuture<>();
        triggers.put(id, f);
        try {
            c.send(Map.of("type", "trigger", "id", id));
            Request done = f.get(5, TimeUnit.MINUTES);
            reply.put("ok", done.ok);
            reply.put("text", done.text);
        } catch (TimeoutException e) {
            throw new JrunException("'jrun dev' no respondió a tiempo");
        } finally {
            triggers.remove(id);
        }
    }

    private void status(Map<String, Object> reply) {
        Runtime rt = Runtime.getRuntime();
        reply.put("version", version);
        reply.put("pid", ProcessHandle.current().pid());
        reply.put("java", System.getProperty("java.version"));
        reply.put("javaHome", System.getProperty("java.home"));
        reply.put("uptimeSeconds", (System.currentTimeMillis() - started) / 1000);
        reply.put("memoryMb", (rt.totalMemory() - rt.freeMemory()) >> 20);
        reply.put("projects", new TreeSet<>(projects.keySet()));
        reply.put("apps", sessions.values().stream().map(s -> s.root.toString()).sorted().toList());
    }

    private void close(String id) {
        Session s = id == null ? null : sessions.remove(id);
        if (s != null) {
            s.close();
            s.onExit.run();
        }
    }

    /**
     * Lee y escribe directamente en el canal: los flujos de Channels comparten un cerrojo y una lectura en espera
     * bloquearía las escrituras.
     */
    private final class Connection implements AutoCloseable {
        private final SocketChannel ch;
        private final ByteBuffer in = ByteBuffer.allocate(64 << 10).flip();
        private final Set<String> sessions = ConcurrentHashMap.newKeySet();
        private volatile String attachedRoot;

        Connection(SocketChannel ch) {
            this.ch = ch;
        }

        String readLine() throws IOException {
            java.io.ByteArrayOutputStream line = new java.io.ByteArrayOutputStream();
            while (true) {
                while (in.hasRemaining()) {
                    byte b = in.get();
                    if (b == '\n') {
                        return line.toString(StandardCharsets.UTF_8);
                    }
                    line.write(b);
                }
                in.clear();
                int n = ch.read(in);
                in.flip();
                if (n < 0) {
                    return null;
                }
            }
        }

        void send(Object message) {
            ByteBuffer b = ByteBuffer.wrap((Json.GSON.toJson(message) + "\n").getBytes(StandardCharsets.UTF_8));
            synchronized (this) {
                try {
                    while (b.hasRemaining()) {
                        ch.write(b);
                    }
                } catch (IOException e) {
                    throw new UncheckedIOException(e);
                }
            }
        }

        void log(String text) {
            boolean verbose = text.startsWith("v:");
            send(Map.of("type", "log", "verbose", verbose, "text", verbose ? text.substring(2) : text));
        }

        @Override
        public void close() throws IOException {
            if (attachedRoot != null) {
                attached.remove(attachedRoot, this);
            }
            sessions.forEach(Server.this::close);
            ch.close();
        }
    }
}
