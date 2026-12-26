package jrun.daemon;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.function.Supplier;

/** Clases del proyecto que javac puede ver en una ronda, indexadas por paquete. */
final class ClassView {
    record Entry(String name, Supplier<byte[]> bytes) {
    }

    private final Map<String, Entry> byName = new HashMap<>();
    private Map<String, List<Entry>> byPackage;

    void add(String name, Supplier<byte[]> bytes) {
        byName.put(name, new Entry(name, bytes));
    }

    Entry get(String name) {
        return byName.get(name);
    }

    List<Entry> inPackage(String pkg) {
        if (byPackage == null) {
            byPackage = new HashMap<>();
            for (Entry e : byName.values()) {
                int i = e.name.lastIndexOf('/');
                byPackage.computeIfAbsent(i < 0 ? "" : e.name.substring(0, i), k -> new ArrayList<>()).add(e);
            }
        }
        return byPackage.getOrDefault(pkg, List.of());
    }
}
