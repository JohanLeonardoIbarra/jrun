package jrun.daemon;

import java.io.IOException;
import java.io.UncheckedIOException;
import java.nio.file.FileVisitResult;
import java.nio.file.Files;
import java.nio.file.NoSuchFileException;
import java.nio.file.Path;
import java.nio.file.SimpleFileVisitor;
import java.nio.file.StandardCopyOption;
import java.nio.file.attribute.BasicFileAttributes;
import java.util.concurrent.atomic.AtomicLong;
import java.util.function.BiConsumer;

final class Files2 {
    private static final AtomicLong TEMP = new AtomicLong(System.nanoTime());

    private Files2() {
    }

    static String stamp(BasicFileAttributes a) {
        return a.lastModifiedTime().toInstant() + "/" + a.size();
    }

    static String stamp(Path p) {
        try {
            return stamp(Files.readAttributes(p, BasicFileAttributes.class));
        } catch (IOException e) {
            return "-";
        }
    }

    static void walk(Path dir, BiConsumer<Path, BasicFileAttributes> visit) {
        walk(dir, null, visit);
    }

    static void walk(Path dir, Path skipped, BiConsumer<Path, BasicFileAttributes> visit) {
        if (!Files.isDirectory(dir)) {
            return;
        }
        try {
            Files.walkFileTree(dir, new SimpleFileVisitor<>() {
                @Override
                public FileVisitResult preVisitDirectory(Path d, BasicFileAttributes a) {
                    String n = d.getFileName().toString();
                    boolean skip = d.equals(skipped) || !d.equals(dir) && (n.equals(".git") || n.equals(".jrun") || n.equals("node_modules"));
                    return skip ? FileVisitResult.SKIP_SUBTREE : FileVisitResult.CONTINUE;
                }

                @Override
                public FileVisitResult visitFile(Path f, BasicFileAttributes a) {
                    visit.accept(f, a);
                    return FileVisitResult.CONTINUE;
                }

                @Override
                public FileVisitResult visitFileFailed(Path f, IOException e) throws IOException {
                    // Los editores crean y borran temporales mientras se recorre el árbol.
                    if (e instanceof NoSuchFileException) {
                        return FileVisitResult.CONTINUE;
                    }
                    throw e;
                }
            });
        } catch (IOException e) {
            throw new UncheckedIOException(e);
        }
    }

    /** Escribe con renombrado para que la app nunca lea un archivo a medias. */
    static void write(Path dest, byte[] data) throws IOException {
        Files.createDirectories(dest.getParent());
        // Nombre único: dos clientes pueden escribir el mismo archivo a la vez.
        Path tmp = dest.resolveSibling(dest.getFileName() + "." + TEMP.incrementAndGet() + ".jrun-tmp");
        Files.write(tmp, data);
        Files.move(tmp, dest, StandardCopyOption.REPLACE_EXISTING, StandardCopyOption.ATOMIC_MOVE);
    }

    static byte[] read(Path p) {
        try {
            return Files.readAllBytes(p);
        } catch (IOException e) {
            throw new UncheckedIOException(e);
        }
    }

    static void deleteTree(Path dir) {
        if (!Files.exists(dir)) {
            return;
        }
        try (var s = Files.walk(dir)) {
            for (Path p : s.sorted(java.util.Comparator.reverseOrder()).toList()) {
                Files.deleteIfExists(p);
            }
        } catch (IOException e) {
            throw new UncheckedIOException(e);
        }
    }
}
