package jrun.daemon;

import java.nio.file.Path;

public final class Main {
    private Main() {
    }

    /** Argumentos: socket, carpeta de los JAR de jrun, versión. */
    public static void main(String[] args) throws Exception {
        new Server(Path.of(args[0]), Path.of(args[1]), args[2]).run();
    }
}
