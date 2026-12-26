package jrun.daemon;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.Collection;
import java.util.Comparator;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CompletionException;
import java.util.concurrent.ExecutorService;
import java.util.function.Consumer;

/** Un proyecto abierto en el daemon: su modelo y el estado de compilación de cada módulo. */
final class Project {
    static final class Build {
        boolean ok = true;
        final List<String> errors = new ArrayList<>();
        final List<String> warnings = new ArrayList<>();
        int compiled;
        int resources;
        boolean full;
        long millis;
        List<ModuleBuilder.Result> modules = new ArrayList<>();
        Model.Module target;
        String main;
    }

    /** El proyecto pide un JDK más nuevo que el que ejecuta este daemon. */
    static final class NeedJdk extends RuntimeException {
        final String home;
        final int version;

        NeedJdk(String home, int version) {
            super("el proyecto necesita Java " + version, null, false, false);
            this.home = home;
            this.version = version;
        }
    }

    private final Path root;
    private final ExecutorService pool;
    private final Path jars;
    private final Map<String, ModuleBuilder> builders = new HashMap<>();
    private Model model;
    /** Módulo elegido automáticamente la última vez. */
    private String autoModule;

    Project(Path root, ExecutorService pool, Path jars) {
        this.root = root;
        this.pool = pool;
        this.jars = jars;
    }

    synchronized Build build(Request r, boolean needMain, Consumer<String> log) throws IOException {
        long start = System.nanoTime();
        loadModel(r, log);
        long imported = System.nanoTime();
        boolean clean = r.refresh;
        Build b = new Build();
        Model.Module target = pick(r);
        if (target == null && needMain && autoModule != null) {
            target = model.module(autoModule);
        }
        Set<Model.Module> order = new LinkedHashSet<>();
        for (Model.Module m : target != null ? List.of(target) : model.modules) {
            order.addAll(model.closure(m));
        }
        compile(r, new ArrayList<>(order), clean, b);
        if (b.ok && needMain) {
            if (target == null) {
                target = runnable(b);
                autoModule = target.id;
            }
            b.main = main(r, target, b);
            Set<Model.Module> needed = new LinkedHashSet<>(model.closure(target));
            b.modules.removeIf(m -> !needed.contains(m.module));
            b.target = target;
        }
        b.millis = (System.nanoTime() - start) / 1_000_000;
        log.accept("v:tiempo: proyecto " + (imported - start) / 1_000_000 + " ms");
        for (ModuleBuilder.Result m : b.modules) {
            if (m.compiled > 0) {
                StringBuilder line = new StringBuilder("v:tiempo: " + m.module.id);
                m.phases.forEach((k, v) -> line.append(", ").append(k).append(' ').append(v / 1_000_000));
                log.accept(line.append(" ms").toString());
            }
        }
        return b;
    }

    private void loadModel(Request r, Consumer<String> log) throws IOException {
        Path state = Path.of(r.state);
        Files.createDirectories(state);
        ignoreInGit(state);
        Path file = state.resolve("model.json");
        if (r.refresh || !Files.exists(file)) {
            model = null;
            builders.clear();
            autoModule = null;
        } else if (model == null) {
            try {
                model = Json.GSON.fromJson(Files.readString(file), Model.class);
                model.locate(state);
            } catch (RuntimeException e) {
                model = null;
            }
        }
        String single = r.build.equals("simple") ? r.file : null;
        boolean valid = model != null && r.build.equals(model.buildSystem) && Importer.hash(root, model).equals(model.hash)
                && (single == null || single.equals(model.modules.get(0).singleFile)) && jarsExist();
        if (valid && !r.build.equals("simple")) {
            return;
        }
        Model fresh = new Importer(root, state, env(r), jars, log).load(r.build, single);
        fresh.hash = Importer.hash(root, fresh);
        fresh.locate(state);
        Files2.write(file, Json.GSON.toJson(fresh).getBytes(StandardCharsets.UTF_8));
        model = fresh;
    }

    /** .jrun se ignora solo, sin tocar el .gitignore del usuario. */
    private static void ignoreInGit(Path state) throws IOException {
        Path f = state.resolve(".gitignore");
        if (!Files.exists(f)) {
            Files.writeString(f, "*\n");
        }
    }

    private static Map<String, String> env(Request r) {
        Map<String, String> env = new HashMap<>(r.env);
        env.put("JAVA_HOME", r.javaHome);
        return env;
    }

    private boolean jarsExist() {
        return model.modules.stream().flatMap(m -> m.runtime.stream())
                .allMatch(d -> d.path == null || !d.path.endsWith(".jar") || Files.exists(Path.of(d.path)));
    }

    private Model.Module pick(Request r) {
        if (r.module != null) {
            Path asDir = Path.of(r.dir).resolve(r.module).normalize();
            return model.modules.stream()
                    .filter(m -> m.id.equals(r.module) || m.id.equals(":" + r.module) || Path.of(m.dir).equals(asDir)
                            || m.id.endsWith(":" + r.module))
                    .findFirst()
                    .orElseThrow(() -> new JrunException("no existe el módulo '" + r.module + "'. Módulos: "
                            + String.join(", ", model.modules.stream().map(m -> m.id).toList())));
        }
        if (model.modules.size() == 1) {
            return model.modules.get(0);
        }
        Path from = r.file != null ? Path.of(r.file) : Path.of(r.dir);
        return model.modules.stream()
                .filter(m -> from.startsWith(m.dir) && !m.dir.equals(model.root))
                .max(Comparator.comparingInt(m -> m.dir.length())).orElse(null);
    }

    private void compile(Request r, List<Model.Module> order, boolean force, Build b) {
        Map<String, CompletableFuture<ModuleBuilder.Result>> futures = new LinkedHashMap<>();
        for (Model.Module m : order) {
            String release = release(m, r);
            if (m.unsupported != null) {
                throw new JrunException("el módulo " + m.id + " contiene código " + m.unsupported
                        + "; jrun solo compila Java");
            }
            List<CompletableFuture<ModuleBuilder.Result>> deps = new ArrayList<>();
            for (Model.Dep d : m.compile) {
                if (d.module != null && futures.containsKey(d.module) && !d.module.equals(m.id)) {
                    deps.add(futures.get(d.module));
                }
            }
            ModuleBuilder builder = builders.computeIfAbsent(m.id, k -> new ModuleBuilder(m));
            futures.put(m.id, CompletableFuture.allOf(deps.toArray(new CompletableFuture<?>[0])).thenApplyAsync(x -> {
                Map<String, Map<String, ClassInfo>> upstream = new HashMap<>();
                for (var f : deps) {
                    ModuleBuilder.Result dep = f.join();
                    if (!dep.ok) {
                        ModuleBuilder.Result skipped = new ModuleBuilder.Result(m);
                        skipped.ok = false;
                        return skipped;
                    }
                    upstream.put(dep.module.classes().toString(), dep.classes);
                }
                return builder.build(m, root, release, upstream, force);
            }, pool));
        }
        // Se espera a todos antes de propagar un fallo: ninguno debe seguir escribiendo después de responder.
        CompletableFuture.allOf(futures.values().toArray(new CompletableFuture<?>[0])).exceptionally(e -> null).join();
        for (var f : futures.values()) {
            ModuleBuilder.Result res;
            try {
                res = f.join();
            } catch (CompletionException e) {
                throw e.getCause() instanceof RuntimeException x ? x : e;
            }
            b.modules.add(res);
            b.ok &= res.ok;
            b.errors.addAll(res.errors);
            b.warnings.addAll(res.warnings);
            b.compiled += res.compiled;
            b.resources += res.resources;
            b.full |= res.full;
        }
    }

    /** Valor de --release, o null si basta con el JDK del daemon. */
    private static String release(Model.Module m, Request r) {
        int daemon = Runtime.version().feature();
        String home = m.javaHome != null ? m.javaHome : r.javaHome;
        int jdk = Launch.javaVersion(home);
        String level = m.release != null ? m.release.toString() : m.target != null ? m.target : m.source;
        int wanted = level == null ? 0 : Integer.parseInt(level.startsWith("1.") ? level.substring(2) : level);
        if (jdk > daemon || wanted > daemon) {
            throw new NeedJdk(jdk > daemon && jdk >= wanted ? home : null, Math.max(jdk, wanted));
        }
        if (m.release != null) {
            return m.release.toString();
        }
        if (jdk != 0 && jdk < daemon) {
            return String.valueOf(wanted != 0 ? wanted : jdk);
        }
        return null;
    }

    private static Model.Module runnable(Build b) {
        List<ModuleBuilder.Result> found = b.modules.stream()
                .filter(r -> r.classes.values().stream().anyMatch(c -> c.springBoot && c.main > 0)).toList();
        if (found.isEmpty()) {
            found = b.modules.stream().filter(r -> r.module.mainClass != null).toList();
        }
        if (found.isEmpty()) {
            found = b.modules.stream().filter(r -> r.classes.values().stream().anyMatch(c -> c.main > 0)).toList();
        }
        if (found.isEmpty()) {
            throw new JrunException("ningún módulo tiene una clase con main");
        }
        if (found.size() > 1) {
            throw new JrunException("hay varios módulos ejecutables, elige uno con --module: "
                    + String.join(", ", found.stream().map(r -> r.module.id).toList()));
        }
        return found.get(0).module;
    }

    private static String main(Request r, Model.Module target, Build b) {
        if (r.main != null) {
            return r.main;
        }
        Collection<ClassInfo> classes = b.modules.stream().filter(m -> m.module == target).findFirst().orElseThrow()
                .classes.values();
        if (r.file != null) {
            List<ClassInfo> inFile = classes.stream().filter(c -> c.main > 0 && c.sources.contains(r.file)).toList();
            if (inFile.isEmpty()) {
                throw new JrunException(r.file + " no tiene un método main");
            }
            return name(inFile.stream().min(Comparator.comparing(c -> c.name)).orElseThrow());
        }
        if (target.mainClass != null) {
            return target.mainClass;
        }
        List<ClassInfo> found = classes.stream().filter(c -> c.springBoot && c.main > 0).toList();
        if (found.isEmpty()) {
            found = classes.stream().filter(c -> c.main == 1).toList();
        }
        if (found.isEmpty()) {
            found = classes.stream().filter(c -> c.main == 2).toList();
        }
        if (found.isEmpty()) {
            throw new JrunException("no hay ninguna clase con main en " + target.dir);
        }
        if (found.size() > 1) {
            throw new JrunException("hay varias clases con main, elige una con --main: "
                    + String.join(", ", found.stream().map(Project::name).sorted().toList()));
        }
        return name(found.get(0));
    }

    private static String name(ClassInfo c) {
        return c.name.replace('/', '.');
    }

    List<String> classpath(Model.Module target) {
        Set<String> cp = new LinkedHashSet<>();
        cp.add(target.classes().toString());
        for (Model.Dep d : target.runtime) {
            Model.Module m = d.module == null ? null : model.module(d.module);
            if (m != null) {
                cp.add(m.classes().toString());
            } else if (d.path != null) {
                cp.add(d.path);
            }
        }
        return new ArrayList<>(cp);
    }

    /** Carpetas que el cliente debe vigilar; el valor indica si también sus subcarpetas. */
    Map<String, Boolean> watch(Build b) {
        Map<String, Boolean> dirs = new LinkedHashMap<>();
        dirs.put(root.toString(), false);
        for (ModuleBuilder.Result r : b.modules) {
            Model.Module m = r.module;
            dirs.putIfAbsent(m.dir, false);
            if (m.singleFile != null) {
                r.classes.values().forEach(c -> c.sources.forEach(s ->
                        dirs.putIfAbsent(Path.of(s).getParent().toString(), false)));
            }
            m.sourceDirs.forEach(d -> dirs.put(d, true));
            m.resourceDirs.forEach(d -> dirs.put(d, true));
        }
        if (Files.isDirectory(root.resolve("gradle"))) {
            dirs.put(root.resolve("gradle").toString(), true);
        }
        return dirs;
    }
}
