package jrun.daemon;

import java.io.IOException;
import java.io.UncheckedIOException;
import java.nio.charset.Charset;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Collection;
import java.util.Deque;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.TreeMap;
import java.util.concurrent.ConcurrentHashMap;
import javax.tools.StandardJavaFileManager;

/** Compilación incremental de un módulo. */
final class ModuleBuilder {
    private static final int MAX_ROUNDS = 8;

    static final class Source {
        String stamp;
        String hash;
    }

    /** Lo que se guarda en disco entre arranques del daemon. */
    static final class State {
        String key;
        Map<String, Source> sources = new HashMap<>();
        Map<String, ClassInfo> classes = new HashMap<>();
        Map<String, Set<String>> imports = new HashMap<>();
        Map<String, Set<String>> genSources = new HashMap<>();
        Map<String, Set<String>> genResources = new HashMap<>();
        /** Recurso → marca de su original. */
        Map<String, String> resources = new TreeMap<>();
        /** Archivos que jrun escribió en la carpeta de clases, con la marca con la que quedaron. */
        Map<String, String> outputs = new HashMap<>();
        /** API de los otros módulos con la que se compiló este por última vez. */
        Map<String, Map<String, ClassInfo.Sig>> upstream = new HashMap<>();
        boolean unknownOrigins;
    }

    static final class Result {
        final Model.Module module;
        boolean ok = true;
        boolean full;
        int compiled;
        int resources;
        List<String> errors = List.of();
        final Map<String, Long> phases = new LinkedHashMap<>();
        List<String> warnings = List.of();
        Map<String, ClassInfo> classes = Map.of();
        Map<String, String> resourceStamps = Map.of();

        Result(Model.Module m) {
            module = m;
        }

        /** Suma a la fase el tiempo desde start y devuelve el instante actual. */
        long phase(String name, long start) {
            long now = System.nanoTime();
            phases.merge(name, now - start, Long::sum);
            return now;
        }
    }

    /** Diferencia de API entre dos versiones de un conjunto de clases. */
    private static final class Diff {
        final Set<String> types = new HashSet<>();
        /** Cambio cuyo alcance no se puede deducir del bytecode. */
        boolean broad;
    }

    private final Path stateFile;
    private final Path dirtyMark;
    private State state;
    private StandardJavaFileManager fm;
    private String fmKey;

    ModuleBuilder(Model.Module m) {
        stateFile = m.out.resolve("state.json");
        dirtyMark = m.out.resolve("state.dirty");
        // La marca indica que el daemon murió entre escribir las clases y guardar el estado.
        if (Files.exists(stateFile) && !Files.exists(dirtyMark)) {
            try {
                state = Json.GSON.fromJson(Files.readString(stateFile), State.class);
            } catch (IOException | RuntimeException e) {
                state = null;
            }
        }
    }

    synchronized Result build(Model.Module m, Path root, String release, Map<String, Map<String, ClassInfo>> upstream,
            boolean force) {
        try {
            return doBuild(m, root, release, upstream, force);
        } catch (IOException e) {
            throw new UncheckedIOException(e);
        }
    }

    private Result doBuild(Model.Module m, Path root, String release, Map<String, Map<String, ClassInfo>> upstream,
            boolean force) throws IOException {
        Result res = new Result(m);
        long t = System.nanoTime();
        State old = state != null && Files.isDirectory(m.classes()) ? state : null;
        Set<String> damaged = old == null ? Set.of() : verify(m, old);

        List<String> cp = m.compile.stream().filter(d -> d.path != null).map(d -> d.path).toList();
        String cpKey = stamps(cp);
        List<String> procPath = m.processorPath.isEmpty() && m.discoverProcessors ? cp : m.processorPath;
        Processors procs = Processors.of(procPath, stamps(procPath));
        List<String> options = options(m, release, procs != null);
        String key = Hash.of(cpKey + options + stamps(procPath) + m.sourceDirs + m.singleFile + m.encoding
                + Runtime.version());

        Map<String, Source> now = scan(m, old);
        Set<String> dirty = new HashSet<>();
        now.forEach((p, s) -> {
            Source before = old == null ? null : old.sources.get(p);
            if (before == null || !before.hash.equals(s.hash)) {
                dirty.add(p);
            }
        });
        if (!damaged.isEmpty()) {
            for (ClassInfo c : old.classes.values()) {
                if (damaged.contains(c.name + ".class")) {
                    dirty.addAll(c.sources);
                }
            }
            old.genResources.forEach((rel, origins) -> {
                if (damaged.contains(rel)) {
                    dirty.addAll(origins);
                }
            });
            dirty.retainAll(now.keySet());
        }
        Set<String> removed = old == null ? new HashSet<>() : new HashSet<>(old.sources.keySet());
        removed.removeAll(now.keySet());

        Diff up = new Diff();
        if (old != null) {
            Set<String> modules = new HashSet<>(upstream.keySet());
            modules.addAll(old.upstream.keySet());
            for (String id : modules) {
                diff(old.upstream.getOrDefault(id, Map.of()), sigs(upstream.getOrDefault(id, Map.of())), up);
            }
        }

        boolean full = force || old == null || !old.key.equals(key);
        boolean anything = full || !dirty.isEmpty() || !removed.isEmpty() || up.broad || !up.types.isEmpty();
        t = res.phase("revisar", t);
        if (!anything) {
            old.sources = now;
            syncResources(m, old, res, damaged);
            res.phase("recursos", t);
            return done(res, old);
        }
        full = full || up.broad || old.unknownOrigins || m.singleFile != null || (procs != null && !procs.isolating());

        Supers supers = new Supers();
        upstream.values().forEach(supers::add);
        if (old != null) {
            supers.add(old.classes);
        }

        Map<String, ClassInfo> infos = full ? new HashMap<>() : new HashMap<>(old.classes);
        Map<String, byte[]> fresh = new HashMap<>();
        Map<String, Set<String>> imports = full ? new HashMap<>() : new HashMap<>(old.imports);
        Map<String, Javac.Generated> genSources = new HashMap<>();
        Map<String, Javac.Generated> genResources = new HashMap<>();
        Set<String> compiled = new HashSet<>();
        boolean unknown = false;
        Set<String> toCompile;
        if (full) {
            toCompile = new HashSet<>(now.keySet());
        } else {
            Diff gone = new Diff();
            gone.types.addAll(up.types);
            for (ClassInfo c : old.classes.values()) {
                if (intersects(c.sources, removed)) {
                    infos.remove(c.name);
                    gone.types.add(c.name);
                    full |= !c.sig.constants.isEmpty();
                }
            }
            imports.keySet().removeAll(removed);
            if (full) {
                infos.clear();
                imports.clear();
                toCompile = new HashSet<>(now.keySet());
            } else {
                toCompile = new HashSet<>(dirty);
                toCompile.addAll(dependents(gone.types, supers, infos.values(), imports));
            }
        }

        for (int round = 1; !toCompile.isEmpty(); round++) {
            Map<String, ClassInfo> before = new HashMap<>();
            for (ClassInfo c : List.copyOf(infos.values())) {
                if (intersects(c.sources, toCompile)) {
                    before.put(c.name, c);
                    infos.remove(c.name);
                    fresh.remove(c.name);
                }
            }
            final Set<String> batch = toCompile;
            genSources.values().removeIf(g -> intersects(g.origins(), batch));
            genResources.values().removeIf(g -> intersects(g.origins(), batch));

            Javac.Output out = Javac.compile(fileManager(m, cp, cpKey), toCompile.stream().sorted().map(Path::of).toList(),
                    view(m, infos.keySet(), fresh, upstream), options, procs == null ? List.of() : procs.create(), root);
            t = res.phase("javac", t);
            res.phases.merge("analizar", out.analysis, Long::sum);
            res.phases.merge("javac", -out.analysis, Long::sum);
            res.warnings = out.warnings;
            if (!out.ok) {
                res.ok = false;
                res.errors = out.errors;
                return res;
            }
            compiled.addAll(toCompile);
            infos.putAll(out.infos);
            fresh.putAll(out.classes);
            imports.keySet().removeAll(toCompile);
            imports.putAll(out.imports);
            genSources.putAll(out.sources);
            genResources.putAll(out.resources);
            unknown |= out.unknownOrigins;
            if (full) {
                break;
            }
            Diff d = new Diff();
            diff(sigs(before), sigs(out.infos), d);
            if (d.broad || unknown || round >= MAX_ROUNDS) {
                full = true;
                infos.clear();
                fresh.clear();
                imports.clear();
                genSources.clear();
                genResources.clear();
                unknown = false;
                toCompile = new HashSet<>(now.keySet());
                continue;
            }
            supers.add(out.infos);
            Set<String> next = dependents(d.types, supers, infos.values(), imports);
            next.removeAll(toCompile);
            toCompile = next;
        }

        t = res.phase("dependencias", t);
        State s = new State();
        s.key = key;
        s.sources = now;
        s.classes = infos;
        s.imports = imports;
        s.unknownOrigins = unknown;
        upstream.forEach((id, classes) -> s.upstream.put(id, sigs(classes)));
        if (m.singleFile != null) {
            addImplicit(s);
        }

        Files.createDirectories(m.out);
        Files.write(dirtyMark, new byte[0]);
        commitClasses(m, old, s, fresh, damaged);
        Set<String> touched = new HashSet<>(compiled);
        touched.addAll(removed);
        s.genSources = commitGenerated(m.generated(), null, old == null ? Map.of() : old.genSources, genSources, touched, full);
        s.genResources =
                commitGenerated(m.classes(), s, old == null ? Map.of() : old.genResources, genResources, touched, full);
        if (old != null) {
            s.resources = old.resources;
        }
        t = res.phase("escribir", t);
        syncResources(m, s, res, damaged);
        t = res.phase("recursos", t);
        state = s;
        save();
        res.phase("guardar estado", t);
        res.full = full;
        res.compiled = compiled.size();
        return done(res, s);
    }

    private static Result done(Result res, State s) {
        res.classes = s.classes;
        res.resourceStamps = Map.copyOf(s.resources);
        return res;
    }

    private void save() throws IOException {
        Files2.write(stateFile, Json.GSON.toJson(state).getBytes(StandardCharsets.UTF_8));
        Files.deleteIfExists(dirtyMark);
    }

    // --- Análisis de cambios

    private static Map<String, ClassInfo.Sig> sigs(Map<String, ClassInfo> classes) {
        Map<String, ClassInfo.Sig> sigs = new HashMap<>(classes.size() * 2);
        classes.forEach((n, c) -> sigs.put(n, c.sig));
        return sigs;
    }

    private static void diff(Map<String, ClassInfo.Sig> old, Map<String, ClassInfo.Sig> now, Diff out) {
        for (var e : now.entrySet()) {
            ClassInfo.Sig before = old.get(e.getKey());
            ClassInfo.Sig after = e.getValue();
            if (before == after) {
                continue;
            }
            if (before == null) {
                out.types.add(e.getKey());
                // Un tipo nuevo puede cambiar a qué se refiere un nombre simple en cualquier archivo.
                out.broad |= after.topLevel;
                continue;
            }
            if (!before.api.equals(after.api)) {
                out.types.add(e.getKey());
            }
            for (var k : before.constants.entrySet()) {
                out.broad |= !k.getValue().equals(after.constants.get(k.getKey()));
            }
            // Un campo final que pasa a ser constante también cambia el código de quien lo usa.
            if (!before.constants.keySet().containsAll(after.constants.keySet())) {
                out.types.add(e.getKey());
            }
        }
        for (var e : old.entrySet()) {
            if (!now.containsKey(e.getKey())) {
                out.types.add(e.getKey());
                out.broad |= !e.getValue().constants.isEmpty();
            }
        }
    }

    /** Relación tipo → subtipos directos. Solo crece: un subtipo de más recompila de más, nunca de menos. */
    private static final class Supers {
        private final Map<String, Set<String>> children = new HashMap<>();

        void add(Map<String, ClassInfo> classes) {
            for (ClassInfo c : classes.values()) {
                for (String s : c.supers) {
                    children.computeIfAbsent(s, k -> new HashSet<>()).add(c.name);
                }
            }
        }

        Set<String> close(Set<String> types) {
            Set<String> all = new HashSet<>(types);
            Deque<String> queue = new ArrayDeque<>(types);
            while (!queue.isEmpty()) {
                for (String c : children.getOrDefault(queue.poll(), Set.of())) {
                    if (all.add(c)) {
                        queue.add(c);
                    }
                }
            }
            return all;
        }
    }

    private static Set<String> dependents(Set<String> types, Supers supers, Collection<ClassInfo> classes,
            Map<String, Set<String>> imports) {
        Set<String> sources = new HashSet<>();
        if (types.isEmpty()) {
            return sources;
        }
        Set<String> changed = supers.close(types);
        for (ClassInfo c : classes) {
            if (intersects(c.refs, changed)) {
                sources.addAll(c.sources);
            }
        }
        // Un import sin usar no llega al bytecode, pero deja de compilar si el tipo desaparece.
        Set<String> dotted = new HashSet<>();
        changed.forEach(n -> dotted.add(n.replace('/', '.').replace('$', '.')));
        imports.forEach((source, names) -> {
            if (intersects(names, dotted)) {
                sources.add(source);
            }
        });
        return sources;
    }

    private static boolean intersects(Set<String> a, Set<String> b) {
        Set<String> small = a.size() < b.size() ? a : b;
        Set<String> big = small == a ? b : a;
        for (String s : small) {
            if (big.contains(s)) {
                return true;
            }
        }
        return false;
    }

    // --- Entradas de javac

    private static Map<String, Source> scan(Model.Module m, State old) {
        Map<String, Source> now = new HashMap<>();
        if (m.singleFile != null) {
            Set<String> files = new HashSet<>(Set.of(m.singleFile));
            if (old != null) {
                files.addAll(old.sources.keySet());
            }
            for (String f : files) {
                if (Files.isRegularFile(Path.of(f))) {
                    now.put(f, source(Path.of(f), Files2.stamp(Path.of(f)), old));
                }
            }
            return now;
        }
        for (String dir : m.sourceDirs) {
            // En carpetas sin src, target queda dentro de las fuentes.
            Files2.walk(Path.of(dir), m.classes().getParent(), (p, a) -> {
                String name = p.getFileName().toString();
                // Todo se compila y ejecuta por classpath, también los proyectos con module-info.
                if (name.endsWith(".java") && !name.equals("module-info.java")) {
                    now.put(p.toString(), source(p, Files2.stamp(a), old));
                }
            });
        }
        return now;
    }

    /** Si solo cambió la fecha (cambio de rama, touch) se conserva el hash y no se recompila. */
    private static Source source(Path p, String stamp, State old) {
        Source before = old == null ? null : old.sources.get(p.toString());
        if (before != null && before.stamp.equals(stamp)) {
            return before;
        }
        Source s = new Source();
        s.stamp = stamp;
        s.hash = Hash.of(Files2.read(p));
        return s;
    }

    private static void addImplicit(State s) {
        for (ClassInfo c : s.classes.values()) {
            for (String src : c.sources) {
                s.sources.computeIfAbsent(src, p -> source(Path.of(p), Files2.stamp(Path.of(p)), null));
            }
        }
    }

    private StandardJavaFileManager fileManager(Model.Module m, List<String> cp, String cpKey) throws IOException {
        if (fm == null || !cpKey.equals(fmKey)) {
            if (fm != null) {
                fm.close();
            }
            createOutput(m.classes());
            Charset cs = m.encoding == null ? StandardCharsets.UTF_8 : Charset.forName(m.encoding);
            fm = Javac.fileManager(cp.stream().map(Path::of).toList(),
                    m.singleFile == null ? List.of() : List.of(Path.of(m.sourceRoot)), m.classes(), cs);
            fmKey = cpKey;
        }
        return fm;
    }

    private static ClassView view(Model.Module m, Set<String> own, Map<String, byte[]> fresh,
            Map<String, Map<String, ClassInfo>> upstream) {
        ClassView view = new ClassView();
        upstream.forEach((dir, classes) -> {
            for (String n : classes.keySet()) {
                Path p = Path.of(dir, n + ".class");
                view.add(n, () -> Files2.read(p));
            }
        });
        for (String n : own) {
            byte[] b = fresh.get(n);
            Path p = m.classes().resolve(n + ".class");
            view.add(n, b != null ? () -> b : () -> Files2.read(p));
        }
        return view;
    }

    static List<String> options(Model.Module m, String release, boolean processors) {
        List<String> o = new ArrayList<>();
        for (int i = 0; i < m.args.size(); i++) {
            String a = m.args.get(i);
            if (Set.of("-d", "-s", "-h", "-processorpath", "--processor-path", "-processor", "--release", "-source",
                    "--source", "-target", "--target", "-proc", "-encoding").contains(a)) {
                i++;
            } else if (!a.startsWith("-Xplugin") && !a.startsWith("-proc:") && !a.equals("-Werror")
                    && !a.startsWith("-Xlint") && !a.equals("-parameters") && !a.startsWith("-g")) {
                o.add(a);
            }
        }
        boolean parameters = m.args.contains("-parameters") || m.spring();
        if (parameters) {
            o.add("-parameters");
        }
        o.add("-g");
        o.add("-Xlint:-options");
        o.add(m.singleFile == null ? "-implicit:none" : "-implicit:class");
        if (!processors) {
            o.add("-proc:none");
        }
        if (release != null) {
            o.addAll(List.of("--release", release));
        } else if (m.source != null || m.target != null) {
            o.addAll(List.of("-source", m.source != null ? m.source : m.target));
            o.addAll(List.of("-target", m.target != null ? m.target : m.source));
        }
        return o;
    }

    private static String stamps(List<String> paths) {
        StringBuilder b = new StringBuilder();
        for (String p : paths) {
            b.append(p).append('=').append(Files2.stamp(Path.of(p))).append('\n');
        }
        return Hash.of(b.toString());
    }

    // --- Salidas

    /**
     * Maven y los IDE también escriben en target. Devuelve los archivos que ya no son los que dejó jrun y borra las
     * clases que no conoce, que Spring podría encontrar al buscar componentes.
     */
    private static Set<String> verify(Model.Module m, State old) throws IOException {
        Path dir = m.classes();
        Map<String, String> now = new HashMap<>();
        Files2.walk(dir, (p, a) -> now.put(dir.relativize(p).toString(), Files2.stamp(a)));
        Set<String> damaged = new HashSet<>();
        old.outputs.forEach((rel, stamp) -> {
            if (!stamp.equals(now.get(rel))) {
                damaged.add(rel);
            }
        });
        for (String rel : now.keySet()) {
            if (rel.endsWith(".class") && !old.outputs.containsKey(rel)) {
                Files.deleteIfExists(dir.resolve(rel));
            }
        }
        return damaged;
    }

    private static void commitClasses(Model.Module m, State old, State now, Map<String, byte[]> fresh,
            Set<String> damaged) throws IOException {
        Path dir = m.classes();
        createOutput(dir);
        if (old == null) {
            // Sin estado fiable, las clases que haya en disco pueden ser de otra versión.
            List<Path> stale = new ArrayList<>();
            Files2.walk(dir, (p, a) -> {
                if (p.toString().endsWith(".class")) {
                    stale.add(p);
                }
            });
            for (Path p : stale) {
                Files.deleteIfExists(p);
            }
        } else {
            now.outputs.putAll(old.outputs);
            for (String n : old.classes.keySet()) {
                if (!now.classes.containsKey(n)) {
                    Files.deleteIfExists(dir.resolve(n + ".class"));
                    now.outputs.remove(n + ".class");
                }
            }
        }
        Map<String, String> written = new ConcurrentHashMap<>();
        fresh.entrySet().parallelStream().forEach(e -> {
            String rel = e.getKey() + ".class";
            ClassInfo before = old == null ? null : old.classes.get(e.getKey());
            if (before == null || !before.bytes.equals(now.classes.get(e.getKey()).bytes) || damaged.contains(rel)) {
                Path file = dir.resolve(rel);
                try {
                    Files2.write(file, e.getValue());
                } catch (IOException x) {
                    throw new UncheckedIOException(x);
                }
                written.put(rel, Files2.stamp(file));
            }
        });
        now.outputs.putAll(written);
    }

    /** Si jrun crea target en un proyecto que no lo usaba, lo oculta a git sin tocar el .gitignore del usuario. */
    private static void createOutput(Path classes) throws IOException {
        Path target = classes.getParent();
        if (!Files.exists(target)) {
            Files.createDirectories(target);
            Files.writeString(target.resolve(".gitignore"), "*\n");
        }
        Files.createDirectories(classes);
    }

    /** outputs es null si dir no es la carpeta de clases. */
    private static Map<String, Set<String>> commitGenerated(Path dir, State outputs, Map<String, Set<String>> old,
            Map<String, Javac.Generated> fresh, Set<String> touched, boolean full) throws IOException {
        Map<String, Set<String>> now = new HashMap<>();
        for (var e : old.entrySet()) {
            if (fresh.containsKey(e.getKey())) {
                continue;
            }
            if (full || intersects(e.getValue(), touched)) {
                Files.deleteIfExists(dir.resolve(e.getKey()));
                if (outputs != null) {
                    outputs.outputs.remove(e.getKey());
                }
            } else {
                now.put(e.getKey(), e.getValue());
            }
        }
        for (var e : fresh.entrySet()) {
            Path file = dir.resolve(e.getKey());
            Files2.write(file, e.getValue().data());
            now.put(e.getKey(), e.getValue().origins());
            if (outputs != null) {
                outputs.outputs.put(e.getKey(), Files2.stamp(file));
            }
        }
        return now;
    }

    private void syncResources(Model.Module m, State s, Result res, Set<String> damaged) throws IOException {
        Map<String, Path> from = new HashMap<>();
        Map<String, String> stamps = new TreeMap<>();
        if (m.toolResources != null) {
            Path tool = Path.of(m.toolResources);
            Set<String> rels = new HashSet<>(m.extras);
            rels.addAll(m.transformed.keySet());
            for (String rel : rels) {
                Path p = tool.resolve(rel);
                if (Files.isRegularFile(p)) {
                    from.put(rel, p);
                    stamps.put(rel, Files2.stamp(p));
                }
            }
        }
        for (String d : m.resourceDirs) {
            Path dir = Path.of(d);
            Files2.walk(dir, (p, a) -> {
                String rel = dir.relativize(p).toString();
                if (!m.excluded.contains(rel) && !m.transformed.containsKey(rel) && !rel.endsWith(".java")) {
                    from.put(rel, p);
                    stamps.put(rel, Files2.stamp(a));
                }
            });
        }
        Map<String, String> before = s.resources;
        boolean changed = false;
        createOutput(m.classes());
        for (var e : stamps.entrySet()) {
            Path dest = m.classes().resolve(e.getKey());
            if (!e.getValue().equals(before.get(e.getKey())) || damaged.contains(e.getKey())
                    || !s.outputs.containsKey(e.getKey())) {
                Files2.write(dest, Files2.read(from.get(e.getKey())));
                s.outputs.put(e.getKey(), Files2.stamp(dest));
                res.resources++;
                changed = true;
            }
        }
        for (String rel : before.keySet()) {
            if (!stamps.containsKey(rel)) {
                Files.deleteIfExists(m.classes().resolve(rel));
                s.outputs.remove(rel);
                changed = true;
            }
        }
        s.resources = stamps;
        if (changed && state == s) {
            save();
        }
    }
}
