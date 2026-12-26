package jrun.daemon;

import static org.junit.jupiter.api.Assertions.assertEquals;

import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
import java.util.Random;
import org.junit.jupiter.api.io.TempDir;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.ValueSource;

/** Aplica cambios al azar y exige que lo incremental sea idéntico a compilar desde cero. */
class FuzzTest {
    private static final int CLASSES = 14;
    private static final int STEPS = Integer.getInteger("jrun.fuzz.steps", 60);
    private static final String[] TYPES = {"int", "long", "String", "Object"};

    @TempDir
    Path dir;

    private static final class Gen {
        boolean exists = true;
        int parent = -1;
        int type;
        int constant;
        boolean isFinal = true;
        boolean overload;
        boolean nested;
        /** Una clase de app con el mismo nombre oculta a la de lib. */
        boolean shadow;
        boolean generic;
        int body;
        List<Integer> uses = new ArrayList<>();
    }

    private final Gen[] gens = new Gen[CLASSES];

    @ParameterizedTest
    @ValueSource(ints = {1, 2, 3, 4, 5, 6, 7, 8})
    void incrementalEqualsClean(int seed) {
        Random rnd = new Random(seed * 7919L + Integer.getInteger("jrun.fuzz.seed", 0));
        Workspace w = new Workspace(dir);
        for (int i = 0; i < CLASSES; i++) {
            gens[i] = new Gen();
            mutateUses(i, rnd);
            save(w, i);
        }
        int good = 0;
        List<String> history = new ArrayList<>();
        for (int step = 0; step < STEPS; step++) {
            int edits = 1 + rnd.nextInt(3);
            for (int e = 0; e < edits; e++) {
                int i = rnd.nextInt(CLASSES);
                history.add(step + ": " + mutate(i, rnd) + " C" + i);
                save(w, i);
            }
            if (rnd.nextInt(10) == 0) {
                w.restart();
            }
            var got = w.build();
            assertEquals(w.clean(), got, () -> "semilla " + seed + "\n" + String.join("\n", history) + "\n" + w.errors);
            good += got != null ? 1 : 0;
            if (got == null && rnd.nextBoolean()) {
                heal(w);
                history.add(step + ": reparado");
            }
        }
        // Si casi nada compilara, la comparación no probaría gran cosa.
        assertEquals(true, good > STEPS / 5, "solo compilaron " + good);
    }

    /** Devuelve el proyecto a un estado que compila, para que la mayoría de los pasos comparen clases. */
    private void heal(Workspace w) {
        for (Gen g : gens) {
            g.exists = true;
            g.shadow = false;
        }
        for (int i = 0; i < CLASSES; i++) {
            save(w, i);
        }
        for (int i = 0; i < CLASSES && w.clean() == null; i++) {
            gens[i].uses.clear();
            save(w, i);
        }
    }

    private String mutate(int i, Random rnd) {
        Gen g = gens[i];
        switch (rnd.nextInt(12)) {
            case 9 -> {
                g.shadow = i % 2 == 0 && !g.shadow;
                return "oculta=" + g.shadow;
            }
            case 0 -> {
                g.type = rnd.nextInt(TYPES.length);
                return "tipo";
            }
            case 1 -> {
                g.constant++;
                return "constante";
            }
            case 2 -> {
                g.isFinal = !g.isFinal;
                return "final";
            }
            case 3 -> {
                g.overload = !g.overload;
                return "sobrecarga";
            }
            case 4 -> {
                g.nested = !g.nested;
                return "anidada";
            }
            case 5 -> {
                g.parent = i == 0 ? -1 : rnd.nextInt(i + 1) - 1;
                return "herencia";
            }
            case 6 -> {
                g.exists = !g.exists || rnd.nextInt(3) > 0;
                return "existe=" + g.exists;
            }
            case 7 -> {
                g.generic = !g.generic;
                return "genérico";
            }
            case 8 -> {
                mutateUses(i, rnd);
                return "usos";
            }
            default -> {
                g.body++;
                for (Gen x : gens) {
                    x.exists = true;
                }
                return "cuerpo";
            }
        }
    }

    private void mutateUses(int i, Random rnd) {
        gens[i].uses.clear();
        for (int n = rnd.nextInt(4); n > 0; n--) {
            // lib (índices pares) no puede usar app (impares).
            int t = rnd.nextInt(CLASSES);
            if (i % 2 == 1 || t % 2 == 0) {
                gens[i].uses.add(t);
            }
        }
    }

    private void save(Workspace w, int changed) {
        for (int i = 0; i < CLASSES; i++) {
            if (gens[i] == null) {
                continue;
            }
            String file = (i % 2 == 0 ? "lib" : "app") + (i % 2 == 0 ? "/z/C" : "/y/C") + i + ".java";
            boolean there = java.nio.file.Files.exists(dir.resolve(file));
            if (!gens[i].exists) {
                if (there) {
                    w.delete(file);
                }
            } else if (!there || i == changed) {
                w.write(file, text(i));
            }
            String shadow = "app/y/C" + i + ".java";
            if (i % 2 == 0 && gens[i].shadow) {
                w.write(shadow, "package y; public class C" + i + " { public static int K" + i + " = 7; public char m" + i
                        + "(Object o) { return 1; } }");
            } else if (i % 2 == 0 && java.nio.file.Files.exists(dir.resolve(shadow))) {
                w.delete(shadow);
            }
        }
    }

    private int parent(int i) {
        int p = gens[i].parent;
        return p >= 0 && i % 2 == 0 && p % 2 == 1 ? -1 : p;
    }

    private String text(int i) {
        Gen g = gens[i];
        String type = TYPES[g.type];
        String value = g.type < 2 ? "0" : "\"\"";
        int parent = parent(i);
        StringBuilder b = new StringBuilder((i % 2 == 0 ? "package z;\n" : "package y;\nimport z.*;\n") + "public class C" + i + (g.generic ? "<T>" : "")
                + (parent >= 0 ? " extends C" + parent : "") + " {\n");
        b.append("  public static ").append(g.isFinal ? "final " : "").append("int K").append(i).append(" = ")
                .append(g.constant).append(";\n");
        b.append("  public ").append(type).append(" m").append(i).append("(Object o) { int q = ").append(g.body)
                .append("; return ").append(value).append("; }\n");
        if (g.overload) {
            b.append("  public ").append(type).append(" m").append(i).append("(String o) { return ").append(value)
                    .append("; }\n");
        }
        if (g.nested) {
            b.append("  public static class N").append(i).append(" { public ").append(type).append(" f; }\n");
        }
        int n = 0;
        for (int t : g.uses) {
            // La mitad de los usos pasan por un miembro heredado.
            int member = t;
            while (n % 2 == 0 && gens[member] != null && parent(member) >= 0) {
                member = parent(member);
            }
            b.append("  public Object u").append(n++).append("() { var r = new C").append(t).append("().m").append(member)
                    .append("(\"s\"); System.out.println(r); return r; }\n");
            b.append("  int k").append(n).append("() { return C").append(t).append(".K").append(member).append("; }\n");
            if (gens[t] != null && gens[t].nested) {
                b.append("  Object n").append(n).append("() { return new C").append(t).append(".N").append(t)
                        .append("().f; }\n");
            }
        }
        return b.append("}\n").toString();
    }
}
