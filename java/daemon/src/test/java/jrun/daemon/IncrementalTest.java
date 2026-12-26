package jrun.daemon;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.nio.file.Path;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

class IncrementalTest {
    @TempDir
    Path dir;
    Workspace w;

    @BeforeEach
    void base() {
        w = new Workspace(dir);
        w.write("lib/p/Base.java", "package p; public class Base { public int v() { return 1; } }");
        w.write("lib/p/Mid.java", "package p; public class Mid extends Base { }");
        w.write("lib/p/K.java", "package p; public class K { public static final int N = 1; public static int x() { return 1; } }");
        w.write("app/q/UseMid.java", "package q; class UseMid { Object r() { return new p.Mid().v(); } }");
        w.write("app/q/UseConst.java", "package q; class UseConst { int r() { return p.K.N; } }");
        w.write("app/q/Alone.java", "package q; class Alone { int r() { return 1; } }");
        assertNotNull(w.build(), () -> w.errors.toString());
        assertEquals(6, w.compiled);
    }

    private void same(int compiled) {
        var got = w.build();
        assertNotNull(got, () -> w.errors.toString());
        assertEquals(w.clean(), got);
        assertEquals(compiled, w.compiled);
    }

    @Test
    void nothing() {
        same(0);
        w.restart();
        same(0);
    }

    @Test
    void bodyOnly() {
        w.write("lib/p/Base.java", "package p; public class Base { public int v() { return 22; } }");
        same(1);
    }

    @Test
    void touchedButEqual() {
        w.write("lib/p/Base.java", "package p; public class Base { public int v() { return 1; } }");
        same(0);
    }

    @Test
    void signatureReachesUsersThroughSubclass() {
        w.write("lib/p/Base.java", "package p; public class Base { public long v() { return 1; } }");
        // Base, Mid y UseMid, que solo menciona Mid.
        same(3);
    }

    @Test
    void constantIsInlined() {
        w.write("lib/p/K.java", "package p; public class K { public static final int N = 2; public static int x() { return 1; } }");
        same(6);
    }

    @Test
    void newTypeShadowsImport() {
        w.write("lib/p/Name.java", "package p; public class Name { public String toString() { return \"p\"; } }");
        w.write("app/q/Star.java", "package q; import p.*; class Star { Object o = new Name(); }");
        assertNotNull(w.build());
        w.write("app/q/Name.java", "package q; class Name { }");
        same(5);
    }

    @Test
    void deletedTypeBreaksUsers() {
        w.delete("lib/p/Mid.java");
        assertNull(w.build());
        assertNull(w.clean());
        w.delete("app/q/UseMid.java");
        same(0);
    }

    @Test
    void unusedImportOfDeletedType() {
        w.write("app/q/Alone.java", "package q; import p.Mid; class Alone { }");
        w.write("app/q/UseMid.java", "package q; class UseMid { }");
        assertNotNull(w.build());
        w.delete("lib/p/Mid.java");
        assertNull(w.build());
    }

    @Test
    void renamedClassLeavesNoOldFile() {
        w.write("app/q/Alone.java", "package q; class Other { int r() { return 1; } }");
        var got = w.build();
        assertNotNull(got);
        assertTrue(got.containsKey("app/q/Other.class") && !got.containsKey("app/q/Alone.class"));
        assertEquals(w.clean(), got);
    }

    @Test
    void downstreamFailureIsRetried() {
        // lib se confirma con la API nueva; app falla y debe seguir pendiente aunque lib ya no cambie.
        w.write("lib/p/Base.java", "package p; public class Base { public void v() { } }");
        assertNull(w.build());
        assertNull(w.build());
        w.restart();
        assertNull(w.build());
        w.write("lib/p/Base.java", "package p; public class Base { public int v() { return 1; } }");
        assertEquals(w.clean(), w.build());
    }

    @Test
    void failureKeepsLastGoodClasses() {
        var before = w.build();
        w.write("app/q/Alone.java", "package q; class Alone { int r() { return x; } }");
        assertNull(w.build());
        assertTrue(w.errors.get(0).startsWith("app/q/Alone.java:1: "), w.errors.get(0));
        w.write("app/q/Alone.java", "package q; class Alone { int r() { return 1; } }");
        assertEquals(before, w.build());
    }

    @Test
    void anonymousAndNestedClasses() {
        w.write("app/q/Alone.java",
                "package q; class Alone { Runnable a = new Runnable() { public void run() { } }; static class In { } }");
        same(1);
        w.write("app/q/Alone.java", "package q; class Alone { static class In { int z; } }");
        same(1);
    }

    @Test
    void outputsChangedByOtherTools() throws Exception {
        var good = w.build();
        Path classes = dir.resolve("out/lib/classes");
        java.nio.file.Files.writeString(classes.resolve("p/Mid.class"), "otra herramienta");
        java.nio.file.Files.delete(classes.resolve("p/Base.class"));
        java.nio.file.Files.writeString(classes.resolve("p/Vieja.class"), "de otra rama");
        java.nio.file.Files.writeString(classes.resolve("nota.txt"), "ajeno");
        var got = w.build();
        assertEquals(2, w.compiled);
        assertEquals("ajeno", java.nio.file.Files.readString(classes.resolve("nota.txt")));
        got.remove("lib/nota.txt");
        assertEquals(good, got);
        same(0, "lib/nota.txt");
    }

    @Test
    void deletedOutputIsRebuilt() {
        var good = w.build();
        Files2.deleteTree(dir.resolve("out/lib/classes"));
        assertEquals(good, w.build());
        assertEquals(3, w.compiled);
    }

    private void same(int compiled, String ignored) {
        var got = w.build();
        got.remove(ignored);
        assertEquals(w.clean(), got);
        assertEquals(compiled, w.compiled);
    }
}
