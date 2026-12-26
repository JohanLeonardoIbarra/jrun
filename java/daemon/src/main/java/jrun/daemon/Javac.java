package jrun.daemon;

import com.sun.source.tree.ImportTree;
import com.sun.source.util.JavacTask;
import com.sun.source.util.TaskEvent;
import com.sun.source.util.TaskListener;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.FileNotFoundException;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.io.StringWriter;
import java.net.URI;
import java.nio.charset.Charset;
import java.nio.charset.StandardCharsets;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.Collection;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import javax.annotation.processing.Processor;
import javax.tools.Diagnostic;
import javax.tools.DiagnosticCollector;
import javax.tools.FileObject;
import javax.tools.ForwardingJavaFileManager;
import javax.tools.JavaCompiler;
import javax.tools.JavaFileManager;
import javax.tools.JavaFileObject;
import javax.tools.SimpleJavaFileObject;
import javax.tools.StandardJavaFileManager;
import javax.tools.StandardLocation;
import javax.tools.ToolProvider;

/** Una llamada a javac dentro del daemon. Todo el resultado queda en memoria hasta que el llamador lo confirma. */
final class Javac {
    static final class Output {
        boolean ok;
        final List<String> errors = new ArrayList<>();
        final List<String> warnings = new ArrayList<>();
        final Map<String, byte[]> classes = new HashMap<>();
        final Map<String, ClassInfo> infos = new HashMap<>();
        /** Fuentes y recursos creados por procesadores, por ruta relativa. */
        final Map<String, Generated> sources = new HashMap<>();
        final Map<String, Generated> resources = new HashMap<>();
        final Map<String, Set<String>> imports = new HashMap<>();
        /** Algún procesador no dijo de qué archivo viene lo que generó. */
        boolean unknownOrigins;
        /** Nanosegundos dedicados a analizar las clases, fuera de javac. */
        long analysis;
    }

    record Generated(byte[] data, Set<String> origins) {
    }

    private static final JavaCompiler COMPILER = ToolProvider.getSystemJavaCompiler();

    private Javac() {
    }

    static StandardJavaFileManager fileManager(List<Path> classpath, List<Path> sourcePath, Path classesOut,
            Charset encoding) throws IOException {
        StandardJavaFileManager fm = COMPILER.getStandardFileManager(null, Locale.getDefault(), encoding);
        fm.setLocationFromPaths(StandardLocation.CLASS_PATH, classpath);
        // Sin SOURCE_PATH javac buscaría fuentes en el classpath.
        fm.setLocationFromPaths(StandardLocation.SOURCE_PATH, sourcePath);
        fm.setLocationFromPaths(StandardLocation.CLASS_OUTPUT, List.of(classesOut));
        return fm;
    }

    static Output compile(StandardJavaFileManager std, Collection<Path> files, ClassView view, List<String> options,
            List<Processor> processors, Path root) {
        Output out = new Output();
        Manager fm = new Manager(std, view, out);
        DiagnosticCollector<JavaFileObject> diags = new DiagnosticCollector<>();
        StringWriter extra = new StringWriter();
        JavacTask task = (JavacTask) COMPILER.getTask(extra, fm, diags, options, null,
                std.getJavaFileObjectsFromPaths(files));
        task.setProcessors(processors);
        task.addTaskListener(new TaskListener() {
            @Override
            public void finished(TaskEvent e) {
                if (e.getKind() == TaskEvent.Kind.PARSE && e.getCompilationUnit() != null) {
                    fm.imports(e.getSourceFile(), e.getCompilationUnit().getImports());
                }
            }
        });
        try {
            out.ok = task.call();
        } catch (RuntimeException e) {
            out.ok = false;
            if (e.getCause() instanceof OutOfMemoryError oom) {
                throw oom;
            }
            Throwable cause = e.getCause() != null ? e.getCause() : e;
            out.errors.add("javac o un procesador de anotaciones falló: " + cause);
        }
        for (Diagnostic<? extends JavaFileObject> d : diags.getDiagnostics()) {
            (d.getKind() == Diagnostic.Kind.ERROR ? out.errors : out.warnings).add(format(d, root));
        }
        if (!out.ok && extra.toString().contains("java.lang.OutOfMemoryError")) {
            throw new OutOfMemoryError("javac");
        }
        if (!out.ok && out.errors.isEmpty()) {
            out.errors.add(extra.toString().isBlank() ? "javac falló sin dar detalles" : extra.toString().trim());
        }
        if (out.ok) {
            long start = System.nanoTime();
            fm.finish();
            out.analysis = System.nanoTime() - start;
        }
        return out;
    }

    private static String format(Diagnostic<? extends JavaFileObject> d, Path root) {
        String msg = d.getMessage(Locale.getDefault());
        if (d.getSource() == null) {
            return msg;
        }
        String file = d.getSource().getName();
        try {
            Path p = Path.of(file);
            file = p.startsWith(root) ? root.relativize(p).toString() : file;
        } catch (RuntimeException ignored) {
            // Fuente en memoria: se deja su nombre.
        }
        StringBuilder b = new StringBuilder(file).append(':').append(d.getLineNumber()).append(": ").append(msg);
        try {
            String text = d.getSource().getCharContent(true).toString();
            String line = text.lines().skip(Math.max(0, d.getLineNumber() - 1)).findFirst().orElse(null);
            if (line != null && d.getColumnNumber() > 0) {
                String shown = line.replace("\t", "        ");
                b.append("\n    ").append(shown).append("\n    ")
                        .append(" ".repeat((int) Math.min(d.getColumnNumber() - 1, 200))).append('^');
            }
        } catch (IOException | RuntimeException ignored) {
            // El mensaje sirve igual sin la línea de código.
        }
        return b.toString();
    }

    private static final class Manager extends ForwardingJavaFileManager<StandardJavaFileManager> {
        private final ClassView view;
        private final Output out;
        private final List<MemFile> written = new ArrayList<>();

        Manager(StandardJavaFileManager std, ClassView view, Output out) {
            super(std);
            this.view = view;
            this.out = out;
        }

        @Override
        public Iterable<JavaFileObject> list(Location loc, String pkg, Set<JavaFileObject.Kind> kinds, boolean recurse)
                throws IOException {
            if (loc == StandardLocation.CLASS_OUTPUT) {
                return List.of();
            }
            Iterable<JavaFileObject> base = super.list(loc, pkg, kinds, recurse);
            if (loc != StandardLocation.CLASS_PATH || !kinds.contains(JavaFileObject.Kind.CLASS)) {
                return base;
            }
            List<ClassView.Entry> own = view.inPackage(pkg.replace('.', '/'));
            if (own.isEmpty()) {
                return base;
            }
            List<JavaFileObject> all = new ArrayList<>();
            own.forEach(e -> all.add(new ViewFile(e)));
            base.forEach(all::add);
            return all;
        }

        @Override
        public String inferBinaryName(Location loc, JavaFileObject f) {
            return f instanceof ViewFile v ? v.entry.name().replace('/', '.') : super.inferBinaryName(loc, f);
        }

        @Override
        public boolean isSameFile(FileObject a, FileObject b) {
            if (a instanceof SimpleJavaFileObject || b instanceof SimpleJavaFileObject) {
                return a.toUri().equals(b.toUri());
            }
            return super.isSameFile(a, b);
        }

        @Override
        public boolean contains(Location loc, FileObject f) throws IOException {
            if (f instanceof ViewFile) {
                return loc == StandardLocation.CLASS_PATH;
            }
            if (f instanceof MemFile m) {
                return loc == m.location;
            }
            return super.contains(loc, f);
        }

        @Override
        public boolean hasLocation(Location loc) {
            return loc == StandardLocation.SOURCE_OUTPUT || super.hasLocation(loc);
        }

        @Override
        public JavaFileObject getJavaFileForInput(Location loc, String name, JavaFileObject.Kind kind)
                throws IOException {
            if (kind == JavaFileObject.Kind.CLASS
                    && (loc == StandardLocation.CLASS_PATH || loc == StandardLocation.CLASS_OUTPUT)) {
                ClassView.Entry e = view.get(name.replace('.', '/'));
                if (e != null) {
                    return new ViewFile(e);
                }
                if (loc == StandardLocation.CLASS_OUTPUT) {
                    return null;
                }
            }
            return loc == StandardLocation.SOURCE_OUTPUT ? null : super.getJavaFileForInput(loc, name, kind);
        }

        @Override
        public JavaFileObject getJavaFileForOutput(Location loc, String name, JavaFileObject.Kind kind,
                FileObject sibling) {
            return output(loc, name.replace('.', '/') + kind.extension, kind, new FileObject[] {sibling});
        }

        // Existe en JavaFileManager desde Java 18; en 17 nadie lo llama y los orígenes quedan como desconocidos.
        public JavaFileObject getJavaFileForOutputForOriginatingFiles(Location loc, String name,
                JavaFileObject.Kind kind, FileObject... origins) {
            return output(loc, name.replace('.', '/') + kind.extension, kind, origins);
        }

        @Override
        public FileObject getFileForOutput(Location loc, String pkg, String rel, FileObject sibling) {
            return resource(loc, pkg, rel, new FileObject[] {sibling});
        }

        public FileObject getFileForOutputForOriginatingFiles(Location loc, String pkg, String rel,
                FileObject... origins) {
            return resource(loc, pkg, rel, origins);
        }

        @Override
        public FileObject getFileForInput(Location loc, String pkg, String rel) throws IOException {
            if (loc == StandardLocation.SOURCE_OUTPUT) {
                throw new FileNotFoundException(rel);
            }
            return super.getFileForInput(loc, pkg, rel);
        }

        private FileObject resource(Location loc, String pkg, String rel, FileObject[] origins) {
            return output(loc, pkg.isEmpty() ? rel : pkg.replace('.', '/') + "/" + rel, JavaFileObject.Kind.OTHER,
                    origins);
        }

        private JavaFileObject output(Location loc, String path, JavaFileObject.Kind kind, FileObject[] siblings) {
            Set<String> origins = new HashSet<>();
            if (siblings != null) {
                for (FileObject f : siblings) {
                    origins.addAll(origins(f));
                }
            }
            MemFile f = new MemFile(loc, path, kind, origins);
            synchronized (written) {
                written.add(f);
            }
            return f;
        }

        private Set<String> origins(FileObject f) {
            if (f instanceof MemFile m) {
                return m.origins;
            }
            if (f == null || f instanceof ViewFile) {
                return Set.of();
            }
            try {
                return "file".equals(f.toUri().getScheme()) ? Set.of(Path.of(f.toUri()).toString()) : Set.of();
            } catch (RuntimeException e) {
                return Set.of();
            }
        }

        void imports(JavaFileObject file, List<? extends ImportTree> imports) {
            for (String source : origins(file)) {
                Set<String> names = new HashSet<>();
                for (ImportTree i : imports) {
                    String n = i.getQualifiedIdentifier().toString();
                    if (i.isStatic()) {
                        n = n.substring(0, n.lastIndexOf('.'));
                    }
                    if (!n.startsWith("java.") && !n.startsWith("javax.")) {
                        names.add(n);
                    }
                }
                synchronized (out) {
                    out.imports.computeIfAbsent(source, k -> new HashSet<>()).addAll(names);
                }
            }
        }

        void finish() {
            List<ClassInfo> infos = written.parallelStream()
                    .filter(f -> f.data != null && f.getKind() == JavaFileObject.Kind.CLASS)
                    .map(f -> ClassAnalyzer.analyze(f.bytes(), f.origins)).toList();
            infos.forEach(i -> out.infos.put(i.name, i));
            for (MemFile f : written) {
                if (f.data == null) {
                    continue;
                }
                byte[] bytes = f.bytes();
                if (f.origins.isEmpty()) {
                    out.unknownOrigins = true;
                }
                if (f.getKind() == JavaFileObject.Kind.CLASS) {
                    out.classes.put(f.path.substring(0, f.path.length() - ".class".length()), bytes);
                } else if (f.location == StandardLocation.SOURCE_OUTPUT) {
                    out.sources.put(f.path, new Generated(bytes, f.origins));
                } else if (f.location == StandardLocation.CLASS_OUTPUT) {
                    out.resources.put(f.path, new Generated(bytes, f.origins));
                }
            }
        }
    }

    private static final class ViewFile extends SimpleJavaFileObject {
        private final ClassView.Entry entry;

        ViewFile(ClassView.Entry e) {
            super(URI.create("jrun:///" + e.name().replace("$", "%24") + ".class"), Kind.CLASS);
            this.entry = e;
        }

        @Override
        public InputStream openInputStream() {
            return new ByteArrayInputStream(entry.bytes().get());
        }
    }

    private static final class MemFile extends SimpleJavaFileObject {
        private final JavaFileManager.Location location;
        private final String path;
        private final Set<String> origins;
        private ByteArrayOutputStream data;

        MemFile(JavaFileManager.Location location, String path, Kind kind, Set<String> origins) {
            super(uri(location, path), kind);
            this.location = location;
            this.path = path;
            this.origins = origins;
        }

        byte[] bytes() {
            return data.toByteArray();
        }

        private static URI uri(JavaFileManager.Location location, String path) {
            try {
                return new URI("jrun-" + location.getName().toLowerCase(Locale.ROOT).replace('_', '-'), "",
                        "/" + path, null);
            } catch (java.net.URISyntaxException e) {
                throw new IllegalArgumentException(path, e);
            }
        }

        @Override
        public OutputStream openOutputStream() {
            data = new ByteArrayOutputStream();
            return data;
        }

        @Override
        public InputStream openInputStream() throws IOException {
            if (data == null) {
                throw new FileNotFoundException(path);
            }
            return new ByteArrayInputStream(data.toByteArray());
        }

        @Override
        public CharSequence getCharContent(boolean ignoreEncodingErrors) throws IOException {
            if (data == null) {
                throw new FileNotFoundException(path);
            }
            return data.toString(StandardCharsets.UTF_8);
        }
    }
}
