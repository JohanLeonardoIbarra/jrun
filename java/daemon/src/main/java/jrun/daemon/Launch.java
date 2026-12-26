package jrun.daemon;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.List;

final class Launch {
    private Launch() {
    }

    /** Comillas de los archivos @argfile de java. */
    static String quote(String s) {
        return '"' + s.replace("\\", "\\\\").replace("\"", "\\\"") + '"';
    }

    static Path argfile(Path dir, List<String> classpath) throws IOException {
        // Un nombre por classpath: otra app del mismo proyecto puede estar arrancando a la vez.
        String cp = String.join(":", classpath);
        Path f = dir.resolve("cp-" + Hash.of(cp) + ".args");
        if (!Files.exists(f)) {
            Files2.write(f, ("-cp " + quote(cp) + "\n").getBytes(java.nio.charset.StandardCharsets.UTF_8));
        }
        return f;
    }

    /** Versión mayor leída del archivo release, sin ejecutar java. 0 si no se sabe. */
    static int javaVersion(String home) {
        String v = release(home, "JAVA_VERSION");
        if (v == null) {
            return 0;
        }
        String[] p = v.split("[._+-]");
        int first = Integer.parseInt(p[0]);
        return first == 1 && p.length > 1 ? Integer.parseInt(p[1]) : first;
    }

    static boolean jetbrains(String home) {
        String v = release(home, "IMPLEMENTOR");
        return v != null && v.contains("JetBrains");
    }

    private static String release(String home, String key) {
        try {
            for (String l : Files.readAllLines(Path.of(home, "release"))) {
                if (l.startsWith(key + "=")) {
                    return l.substring(key.length() + 1).replace("\"", "");
                }
            }
        } catch (IOException e) {
            return null;
        }
        return null;
    }
}
