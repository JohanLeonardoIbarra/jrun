package jrun.daemon;

import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStreamReader;
import java.io.UncheckedIOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Deque;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.TreeSet;
import java.util.function.Consumer;
import java.util.stream.Stream;

/** Obtiene el modelo del proyecto. Es la única parte que ejecuta Gradle o Maven. */
final class Importer {
    private final Path root;
    private final Path state;
    private final Map<String, String> env;
    private final Path jars;
    private final Consumer<String> log;

    Importer(Path root, Path state, Map<String, String> env, Path jars, Consumer<String> log) {
        this.root = root;
        this.state = state;
        this.env = env;
        this.jars = jars;
        this.log = log;
    }

    Model load(String buildSystem, String singleFile) {
        Model m = switch (buildSystem) {
            case "gradle" -> gradle();
            case "maven" -> maven();
            default -> simple(singleFile);
        };
        m.buildSystem = buildSystem;
        m.root = root.toString();
        for (Model.Module mod : m.modules) {
            mod.sourceDirs.removeIf(d -> !Files.isDirectory(Path.of(d)));
            classifyResources(mod);
        }
        return m;
    }

    private Model gradle() {
        Path out = state.resolve("import");
        Files2.deleteTree(out);
        Path script = state.resolve("init.gradle");
        try {
            Files.createDirectories(out);
            try (var in = Importer.class.getResourceAsStream("/jrun-init.gradle")) {
                Files.write(script, in.readAllBytes());
            }
        } catch (IOException e) {
            throw new UncheckedIOException(e);
        }
        Path wrapper = root.resolve("gradlew");
        List<String> cmd = new ArrayList<>(tool(wrapper, "gradle"));
        cmd.addAll(List.of("jrunModel", "--init-script", script.toString(), "-Djrun.out=" + out, "--console=plain",
                "-Dorg.gradle.configuration-cache=false", "-Dorg.gradle.unsafe.isolated-projects=false"));
        exec(cmd, "Gradle");
        return read(out);
    }

    private Model maven() {
        Path out = state.resolve("import");
        Files2.deleteTree(out);
        Path tool = state.resolve("tool");
        Files2.deleteTree(tool);
        try {
            Files.createDirectories(out);
        } catch (IOException e) {
            throw new UncheckedIOException(e);
        }
        List<String> cmd = new ArrayList<>(tool(root.resolve("mvnw"), "mvn"));
        // Con maven.main.skip la fase compile no compila, pero Maven ya resuelve los módulos hermanos.
        cmd.addAll(List.of("-B", "-Dmaven.ext.class.path=" + jars.resolve("maven-ext.jar"), "-Djrun.out=" + out,
                "-Djrun.tool=" + tool, "-Dmaven.main.skip=true", "compile"));
        exec(cmd, "Maven");
        return read(out);
    }

    private static List<String> tool(Path wrapper, String fallback) {
        // Con sh funciona aunque el wrapper haya perdido el permiso de ejecución.
        return Files.isRegularFile(wrapper) ? List.of("sh", wrapper.toString()) : List.of(fallback);
    }

    private Model read(Path dir) {
        Model m = new Model();
        try (Stream<Path> files = Files.list(dir)) {
            for (Path p : files.sorted().toList()) {
                m.modules.add(Json.GSON.fromJson(Files.readString(p), Model.Module.class));
            }
        } catch (IOException e) {
            throw new UncheckedIOException(e);
        }
        if (m.modules.isEmpty()) {
            throw new JrunException("el proyecto no tiene ningún módulo Java");
        }
        return m;
    }

    private void exec(List<String> cmd, String name) {
        log.accept("importando el proyecto con " + name + "...");
        ProcessBuilder pb = new ProcessBuilder(cmd).directory(root.toFile()).redirectErrorStream(true);
        pb.redirectInput(ProcessBuilder.Redirect.from(new java.io.File("/dev/null")));
        pb.environment().clear();
        pb.environment().putAll(env);
        // ProcessBuilder busca el programa en el PATH del daemon, no en el del cliente.
        String program = cmd.get(0);
        List<String> resolved = new ArrayList<>(cmd);
        resolved.set(0, which(program));
        pb.command(resolved);
        Deque<String> tail = new ArrayDeque<>();
        try {
            Process p = pb.start();
            try (BufferedReader r = new BufferedReader(new InputStreamReader(p.getInputStream(),
                    StandardCharsets.UTF_8))) {
                for (String l; (l = r.readLine()) != null;) {
                    log.accept("v:" + l);
                    tail.add(l);
                    if (tail.size() > 40) {
                        tail.poll();
                    }
                }
            }
            if (p.waitFor() != 0) {
                throw new JrunException(name + " falló:\n" + String.join("\n", tail));
            }
        } catch (IOException e) {
            throw new JrunException("no se pudo ejecutar " + name + ": " + e.getMessage());
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new JrunException("import interrumpido");
        }
    }

    private String which(String program) {
        for (String d : env.getOrDefault("PATH", "").split(":")) {
            Path p = Path.of(d.isEmpty() ? "." : d, program);
            if (Files.isExecutable(p) && !Files.isDirectory(p)) {
                return p.toString();
            }
        }
        throw new JrunException("no se encontró '" + program + "' en el PATH y el proyecto no incluye su wrapper");
    }

    private Model simple(String singleFile) {
        Model model = new Model();
        Model.Module m = new Model.Module();
        m.id = ":";
        m.dir = root.toString();
        model.modules.add(m);
        if (singleFile != null) {
            m.singleFile = singleFile;
            m.sourceRoot = root.toString();
            return model;
        }
        Path maven = root.resolve("src/main/java");
        Path src = root.resolve("src");
        m.sourceDirs.add((Files.isDirectory(maven) ? maven : Files.isDirectory(src) ? src : root).toString());
        for (String r : List.of("src/main/resources", "resources")) {
            if (Files.isDirectory(root.resolve(r))) {
                m.resourceDirs.add(root.resolve(r).toString());
            }
        }
        for (String l : List.of("lib", "libs")) {
            Files2.walk(root.resolve(l), (p, a) -> {
                if (p.toString().endsWith(".jar")) {
                    m.compile.add(Model.Dep.path(p.toString()));
                }
            });
        }
        m.compile.sort((a, b) -> a.path.compareTo(b.path));
        m.runtime.addAll(m.compile);
        return model;
    }

    /** Compara src con lo que dejó la herramienta para saber qué recursos no se pueden copiar tal cual. */
    private static void classifyResources(Model.Module m) {
        if (m.toolResources == null || !Files.isDirectory(Path.of(m.toolResources))) {
            m.toolResources = null;
            return;
        }
        Path tool = Path.of(m.toolResources);
        Set<String> raw = new TreeSet<>();
        for (String d : m.resourceDirs) {
            Path dir = Path.of(d);
            Files2.walk(dir, (p, a) -> {
                String rel = dir.relativize(p).toString();
                raw.add(rel);
                Path processed = tool.resolve(rel);
                if (!Files.isRegularFile(processed)) {
                    m.excluded.add(rel);
                } else if (!Arrays.equals(Files2.read(p), Files2.read(processed))) {
                    m.transformed.put(rel, p + "|" + Files2.stamp(a));
                }
            });
        }
        Files2.walk(tool, (p, a) -> {
            String rel = tool.relativize(p).toString();
            if (!raw.contains(rel) && !rel.endsWith(".class")) {
                m.extras.add(rel);
            }
        });
    }

    /** Cambia cuando hay que volver a preguntar a Gradle/Maven. */
    static String hash(Path root, Model known) {
        TreeSet<Path> files = new TreeSet<>();
        Set<Path> dirs = new TreeSet<>(Set.of(root));
        if (known != null) {
            known.modules.forEach(m -> dirs.add(Path.of(m.dir)));
        }
        for (Path d : dirs) {
            try (Stream<Path> s = Files.list(d)) {
                s.filter(p -> {
                    String n = p.getFileName().toString();
                    return n.endsWith(".gradle") || n.endsWith(".gradle.kts") || n.equals("pom.xml")
                            || n.equals("gradle.properties") || n.equals(".sdkmanrc") || n.endsWith(".lockfile");
                }).forEach(files::add);
            } catch (IOException e) {
                // Un módulo borrado ya cambia el hash por ausencia.
            }
        }
        for (String d : List.of("gradle", ".mvn", "buildSrc/src", "build-logic")) {
            Files2.walk(root.resolve(d), (p, a) -> {
                if (!p.toString().contains("/build/")) {
                    files.add(p);
                }
            });
        }
        for (String f : List.of("buildSrc/build.gradle", "buildSrc/build.gradle.kts")) {
            if (Files.exists(root.resolve(f))) {
                files.add(root.resolve(f));
            }
        }
        StringBuilder b = new StringBuilder("v1\n");
        for (Path p : files) {
            if (Files.isRegularFile(p)) {
                b.append(p).append('=').append(Hash.of(Files2.read(p))).append('\n');
            }
        }
        if (known != null) {
            for (Model.Module m : known.modules) {
                m.transformed.values().forEach(t -> {
                    String file = t.substring(0, t.lastIndexOf('|'));
                    b.append(file).append('|').append(Files2.stamp(Path.of(file))).append('\n');
                });
            }
        }
        return Hash.of(b.toString());
    }
}
