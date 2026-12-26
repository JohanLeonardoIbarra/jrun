package jrun.daemon;

import java.nio.file.Path;
import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.TreeMap;
import java.util.TreeSet;

/** El proyecto tal como lo describe Gradle, Maven o la estructura de carpetas. Se guarda como JSON. */
final class Model {
    static final class Dep {
        String module;
        String path;

        static Dep module(String id) {
            Dep d = new Dep();
            d.module = id;
            return d;
        }

        static Dep path(String p) {
            Dep d = new Dep();
            d.path = p;
            return d;
        }
    }

    static final class Module {
        String id;
        String dir;
        List<String> sourceDirs = new ArrayList<>();
        /** Archivo suelto: se compila él y lo que use desde sourceRoot. */
        String singleFile;
        String sourceRoot;
        List<String> resourceDirs = new ArrayList<>();
        /** Donde Gradle/Maven dejó los recursos ya procesados. */
        String toolResources;
        /** Recursos que el build modifica al copiar (filtros, expand), con la marca que tenían. */
        Map<String, String> transformed = new TreeMap<>();
        Set<String> excluded = new TreeSet<>();
        /** Recursos que solo existen en la salida de la herramienta (build-info.properties, etc.). */
        Set<String> extras = new TreeSet<>();
        List<Dep> compile = new ArrayList<>();
        List<Dep> runtime = new ArrayList<>();
        List<String> processorPath = new ArrayList<>();
        /** Maven busca procesadores en el classpath si no se declaran. */
        boolean discoverProcessors;
        List<String> args = new ArrayList<>();
        Integer release;
        String source;
        String target;
        String encoding;
        String mainClass;
        List<String> jvmArgs = new ArrayList<>();
        /** JDK propio del módulo (toolchain); null si usa el del proyecto. */
        String javaHome;
        /** Lenguaje no soportado que se encontró, o null. */
        String unsupported;

        /** Carpeta de clases si el build la cambia; por defecto, target/classes. */
        String output;

        /** Donde jrun guarda lo que recuerda del módulo. */
        transient Path out;

        /** Clases y recursos juntos, como Maven y los IDE. Un archivo suelto no deja nada junto a él. */
        Path classes() {
            if (output != null) {
                return Path.of(output);
            }
            return singleFile != null ? out.resolve("classes") : Path.of(dir, "target", "classes");
        }

        Path generated() {
            return classes().resolveSibling("generated-sources").resolve("annotations");
        }

        boolean spring() {
            return runtime.stream().anyMatch(d -> d.path != null && d.path.contains("spring-core"));
        }

        boolean springBoot() {
            return runtime.stream().anyMatch(d -> d.path != null && d.path.contains("spring-boot"));
        }
    }

    String buildSystem;
    String root;
    String hash;
    List<Module> modules = new ArrayList<>();

    transient Path state;

    Module module(String id) {
        return modules.stream().filter(m -> m.id.equals(id)).findFirst().orElse(null);
    }

    void locate(Path stateDir) {
        state = stateDir;
        for (Module m : modules) {
            String name = m.id.replaceAll("[^A-Za-z0-9._-]+", "_");
            m.out = stateDir.resolve("modules").resolve(name.isEmpty() || name.equals("_") ? "root" : name);
        }
    }

    /** El módulo y todos los que necesita para compilar o ejecutarse, dependencias primero. */
    List<Module> closure(Module start) {
        Set<Module> done = new LinkedHashSet<>();
        visit(start, done, new LinkedHashSet<>());
        return new ArrayList<>(done);
    }

    private void visit(Module m, Set<Module> done, Set<Module> path) {
        if (done.contains(m)) {
            return;
        }
        if (!path.add(m)) {
            throw new JrunException("dependencia circular entre módulos: " + m.id);
        }
        for (List<Dep> deps : List.of(m.compile, m.runtime)) {
            for (Dep d : deps) {
                Module next = d.module == null ? null : module(d.module);
                if (next != null && next != m) {
                    visit(next, done, path);
                }
            }
        }
        path.remove(m);
        done.add(m);
    }
}
