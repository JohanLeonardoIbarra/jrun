package jrun.daemon;

import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStreamReader;
import java.net.URL;
import java.net.URLClassLoader;
import java.nio.charset.StandardCharsets;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Enumeration;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import javax.annotation.processing.Processor;

/** Procesadores de anotaciones de un módulo, con su classloader ya caliente entre compilaciones. */
final class Processors {
    private static final Map<String, Processors> CACHE = new ConcurrentHashMap<>();
    /** Solo generan ayuda para el IDE y obligarían a recompilar todo en cada cambio. */
    private static final Set<String> SKIPPED =
            Set.of("org.springframework.boot.configurationprocessor.ConfigurationMetadataAnnotationProcessor");

    private final URLClassLoader loader;
    private final List<String> names = new ArrayList<>();
    private boolean isolating = true;

    private Processors(List<String> path) throws IOException {
        List<URL> urls = new ArrayList<>();
        for (String p : path) {
            urls.add(Path.of(p).toUri().toURL());
        }
        loader = new URLClassLoader(urls.toArray(new URL[0]), new CompilerOnly());
        for (String n : lines("META-INF/services/" + Processor.class.getName())) {
            if (!SKIPPED.contains(n) && !names.contains(n)) {
                names.add(n);
            }
        }
        Set<String> declared = new HashSet<>();
        for (String l : lines("META-INF/gradle/incremental.annotation.processors")) {
            String[] parts = l.split(",");
            if (parts.length == 2 && parts[1].trim().equalsIgnoreCase("isolating")) {
                declared.add(parts[0].trim());
            }
        }
        isolating = declared.containsAll(names);
    }

    /** La clave incluye la fecha de los JAR: una versión SNAPSHOT nueva carga un classloader nuevo. */
    static Processors of(List<String> path, String key) {
        if (path.isEmpty()) {
            return null;
        }
        Processors p = CACHE.computeIfAbsent(key, k -> {
            try {
                return new Processors(path);
            } catch (IOException e) {
                throw new JrunException("no se pudieron cargar los procesadores de anotaciones: " + e.getMessage());
            }
        });
        return p.names.isEmpty() ? null : p;
    }

    boolean isolating() {
        return isolating;
    }

    /** Los procesadores guardan estado, así que cada compilación usa instancias nuevas. */
    List<Processor> create() {
        List<Processor> list = new ArrayList<>();
        for (String n : names) {
            try {
                list.add((Processor) loader.loadClass(n).getDeclaredConstructor().newInstance());
            } catch (ReflectiveOperationException | LinkageError e) {
                throw new JrunException("no se pudo iniciar el procesador " + n + ": " + e);
            }
        }
        return list;
    }

    private List<String> lines(String resource) throws IOException {
        List<String> lines = new ArrayList<>();
        for (URL u : Collections.list(loader.findResources(resource))) {
            var c = u.openConnection();
            c.setUseCaches(false);
            try (BufferedReader r = new BufferedReader(new InputStreamReader(c.getInputStream(),
                    StandardCharsets.UTF_8))) {
                r.lines().map(l -> l.replaceAll("#.*", "").trim()).filter(l -> !l.isEmpty()).forEach(lines::add);
            }
        }
        return lines;
    }

    /** Deja ver el JDK y javac (Lombok lo necesita), pero no las bibliotecas del daemon. */
    private static final class CompilerOnly extends ClassLoader {
        CompilerOnly() {
            super(ClassLoader.getPlatformClassLoader());
        }

        @Override
        protected Class<?> findClass(String name) throws ClassNotFoundException {
            if (name.startsWith("com.sun.") || name.startsWith("jdk.")) {
                return ClassLoader.getSystemClassLoader().loadClass(name);
            }
            throw new ClassNotFoundException(name);
        }

        @Override
        public Enumeration<URL> getResources(String name) {
            return Collections.emptyEnumeration();
        }
    }
}
