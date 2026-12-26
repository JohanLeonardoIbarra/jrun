package jrun.daemon;

import java.io.DataInputStream;
import java.io.DataOutputStream;
import java.io.IOException;
import java.nio.ByteBuffer;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardCopyOption;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collection;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.TimeUnit;
import java.util.stream.LongStream;
import java.util.zip.ZipFile;

/**
 * Archivo AppCDS con las clases de las dependencias.
 *
 * <p>CDS exige que el classpath empiece igual que al crearlo y no admite carpetas, así que el archivo se crea solo
 * con los JAR y las carpetas del proyecto pasan al final. Ese cambio de orden solo es seguro si ningún nombre del
 * proyecto existe también en un JAR, y por eso se guarda un índice de los nombres de los JAR.
 */
final class Cds {
    private static final Set<String> RUNNING = ConcurrentHashMap.newKeySet();
    private static final Map<String, long[]> INDEX = new ConcurrentHashMap<>();

    private final Path dir;
    private final ExecutorService background;

    Cds(Path dir, ExecutorService background) {
        this.dir = dir;
        this.background = background;
    }

    /** Qué cambia en el lanzamiento, y qué hacer cuando la app termine. */
    record Plan(List<String> jvmArgs, List<String> classpath, Runnable onExit) {
    }

    Plan plan(String javaHome, int javaVersion, List<String> classpath, Collection<String> projectNames,
            List<String> userArgs) {
        Plan none = new Plan(List.of(), classpath, () -> { });
        List<String> jars = classpath.stream().filter(p -> p.endsWith(".jar") && Files.isRegularFile(Path.of(p))).toList();
        if (javaVersion < 13 || jars.isEmpty() || userArgs.stream().anyMatch(a -> a.startsWith("-Xshare")
                || a.contains("SharedArchiveFile") || a.contains("AOT") || a.contains("SharedClassListFile"))) {
            return none;
        }
        StringBuilder id = new StringBuilder(javaHome).append(Files2.stamp(Path.of(javaHome, "release")));
        jars.forEach(j -> id.append('\n').append(j).append(Files2.stamp(Path.of(j))));
        String key = Hash.of(id.toString());
        Path archive = dir.resolve(key + ".jsa");
        if (Files.exists(archive)) {
            long[] names = INDEX.computeIfAbsent(key, k -> readIndex(dir.resolve(k + ".idx")));
            if (names == null || projectNames.stream().anyMatch(n -> !n.startsWith("META-INF/")
                    && Arrays.binarySearch(names, hash(n)) >= 0)) {
                return none;
            }
            List<String> cp = new ArrayList<>(jars);
            classpath.stream().filter(p -> !jars.contains(p)).forEach(cp::add);
            return new Plan(List.of("-XX:SharedArchiveFile=" + archive, "-Xshare:auto", "-Xlog:cds=off"), cp,
                    () -> { });
        }
        try {
            Files.createDirectories(dir);
        } catch (IOException e) {
            return none;
        }
        Path list = dir.resolve(key + "." + System.nanoTime() + ".lst");
        return new Plan(List.of("-XX:DumpLoadedClassList=" + list), classpath,
                () -> background.execute(() -> create(key, javaHome, jars, list)));
    }

    private void create(String key, String javaHome, List<String> jars, Path list) {
        Path archive = dir.resolve(key + ".jsa");
        Path tmp = dir.resolve(key + ".jsa.tmp");
        if (!RUNNING.add(key)) {
            return;
        }
        try {
            if (Files.exists(archive) || !Files.exists(list) || Files.size(list) == 0) {
                return;
            }
            Path args = dir.resolve(key + ".args");
            Files.writeString(args, "-cp " + Launch.quote(String.join(":", jars)) + "\n");
            Process p = new ProcessBuilder("nice", "-n", "15", javaHome + "/bin/java", "-Xshare:dump",
                    "-XX:SharedArchiveFile=" + tmp, "-XX:SharedClassListFile=" + list, "@" + args)
                    .redirectErrorStream(true).redirectOutput(ProcessBuilder.Redirect.DISCARD).start();
            boolean ended = p.waitFor(3, TimeUnit.MINUTES);
            if (!ended) {
                p.destroyForcibly();
            }
            if (ended && p.exitValue() == 0 && Files.exists(tmp)) {
                writeIndex(dir.resolve(key + ".idx"), jars);
                Files.move(tmp, archive, StandardCopyOption.ATOMIC_MOVE);
            }
            Files.deleteIfExists(args);
        } catch (IOException e) {
            System.err.println("cds: " + e);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        } finally {
            RUNNING.remove(key);
            try {
                Files.deleteIfExists(list);
                Files.deleteIfExists(tmp);
            } catch (IOException ignored) {
                // Restos sin efecto: el próximo intento usa otro nombre.
            }
        }
    }

    private static void writeIndex(Path file, List<String> jars) throws IOException {
        LongStream.Builder names = LongStream.builder();
        for (String j : jars) {
            try (ZipFile z = new ZipFile(j)) {
                z.stream().filter(e -> !e.isDirectory()).forEach(e -> names.add(hash(e.getName())));
            }
        }
        long[] sorted = names.build().sorted().distinct().toArray();
        try (DataOutputStream out = new DataOutputStream(Files.newOutputStream(file))) {
            ByteBuffer b = ByteBuffer.allocate(sorted.length * 8);
            b.asLongBuffer().put(sorted);
            out.write(b.array());
        }
    }

    private static long[] readIndex(Path file) {
        try (DataInputStream in = new DataInputStream(Files.newInputStream(file))) {
            ByteBuffer b = ByteBuffer.wrap(in.readAllBytes());
            long[] names = new long[b.remaining() / 8];
            b.asLongBuffer().get(names);
            return names;
        } catch (IOException e) {
            return null;
        }
    }

    private static long hash(String s) {
        long h = 0xcbf29ce484222325L;
        for (int i = 0; i < s.length(); i++) {
            h = (h ^ s.charAt(i)) * 0x100000001b3L;
        }
        return h;
    }
}
