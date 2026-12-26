package jrun.daemon;

import java.io.IOException;
import java.io.UncheckedIOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.TreeMap;

/** Dos módulos, lib ← app, compilados directamente con ModuleBuilder. */
final class Workspace {
    final Path root;
    private final Map<String, ModuleBuilder> builders = new HashMap<>();
    private final Path out;
    int cleans;
    /** Archivos compilados en la última llamada a build. */
    int compiled;
    List<String> errors = List.of();

    Workspace(Path root) {
        this.root = root;
        this.out = root.resolve("out");
    }

    void write(String file, String text) {
        try {
            Path p = root.resolve(file);
            Files.createDirectories(p.getParent());
            Files.writeString(p, text);
        } catch (IOException e) {
            throw new UncheckedIOException(e);
        }
    }

    void delete(String file) {
        try {
            Files.delete(root.resolve(file));
        } catch (IOException e) {
            throw new UncheckedIOException(e);
        }
    }

    /** Clases resultantes por módulo y nombre, o null si no compila. */
    Map<String, String> build() {
        return build(out, builders);
    }

    Map<String, String> clean() {
        Path dir = root.resolve("clean" + cleans++);
        int before = compiled;
        List<String> beforeErrors = errors;
        Map<String, String> r = build(dir, new HashMap<>());
        compiled = before;
        errors = beforeErrors;
        Files2.deleteTree(dir);
        return r;
    }

    /** Como si el daemon se reiniciara: el estado se lee del disco. */
    void restart() {
        builders.clear();
    }

    private Map<String, String> build(Path to, Map<String, ModuleBuilder> with) {
        compiled = 0;
        errors = new ArrayList<>();
        Map<String, Map<String, ClassInfo>> upstream = new HashMap<>();
        Map<String, String> all = new TreeMap<>();
        for (String id : List.of("lib", "app")) {
            Model.Module m = new Model.Module();
            m.id = id;
            m.dir = root.resolve(id).toString();
            m.sourceDirs.add(m.dir);
            m.out = to.resolve(id);
            m.output = m.out.resolve("classes").toString();
            ModuleBuilder.Result r = with.computeIfAbsent(id, k -> new ModuleBuilder(m))
                    .build(m, root, null, upstream, false);
            compiled += r.compiled;
            errors.addAll(r.errors);
            if (!r.ok) {
                return null;
            }
            upstream = Map.of(m.classes().toString(), r.classes);
            Files2.walk(m.classes(), (p, a) ->
                    all.put(id + "/" + m.classes().relativize(p), Hash.of(Files2.read(p))));
        }
        return all;
    }
}
