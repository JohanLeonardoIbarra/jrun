package jrun.agent;

import java.io.BufferedInputStream;
import java.io.BufferedReader;
import java.io.DataInputStream;
import java.io.DataOutputStream;
import java.io.FileInputStream;
import java.io.InputStreamReader;
import java.lang.instrument.ClassDefinition;
import java.lang.instrument.Instrumentation;
import java.net.InetAddress;
import java.net.Socket;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

/**
 * Vive dentro de la app y redefine las clases que envía el daemon.
 * El argumento es la ruta de un archivo privado con el puerto y el token, para no exponerlos en la lista de procesos.
 */
public final class JrunAgent {
    private JrunAgent() {
    }

    public static void premain(final String args, final Instrumentation inst) {
        Thread t = new Thread(new Runnable() {
            @Override
            public void run() {
                try {
                    serve(args, inst);
                } catch (Throwable ignored) {
                    // Sin daemon no hay hot swap, pero la app debe seguir funcionando igual.
                }
            }
        }, "jrun-agent");
        t.setDaemon(true);
        t.start();
    }

    private static void serve(String file, Instrumentation inst) throws Exception {
        int port;
        String token;
        try (BufferedReader r = new BufferedReader(new InputStreamReader(new FileInputStream(file), "UTF-8"))) {
            port = Integer.parseInt(r.readLine());
            token = r.readLine();
        }
        try (Socket s = new Socket(InetAddress.getLoopbackAddress(), port)) {
            s.setTcpNoDelay(true);
            DataInputStream in = new DataInputStream(new BufferedInputStream(s.getInputStream()));
            DataOutputStream out = new DataOutputStream(s.getOutputStream());
            out.writeUTF(token);
            out.flush();
            while (true) {
                int n = in.readInt();
                Map<String, byte[]> classes = new HashMap<String, byte[]>();
                for (int i = 0; i < n; i++) {
                    String name = in.readUTF();
                    byte[] b = new byte[in.readInt()];
                    in.readFully(b);
                    classes.put(name, b);
                }
                String error = "";
                try {
                    redefine(inst, classes);
                } catch (Throwable e) {
                    error = String.valueOf(e.getMessage() != null ? e.getMessage() : e);
                }
                out.writeUTF(error.length() > 2000 ? error.substring(0, 2000) : error);
                out.flush();
            }
        }
    }

    /** Las clases aún no cargadas se omiten: la JVM leerá la versión nueva del disco. */
    private static void redefine(Instrumentation inst, Map<String, byte[]> classes) throws Exception {
        List<ClassDefinition> defs = new ArrayList<ClassDefinition>();
        for (Class<?> c : inst.getAllLoadedClasses()) {
            byte[] b = classes.get(c.getName());
            if (b != null) {
                defs.add(new ClassDefinition(c, b));
            }
        }
        if (!defs.isEmpty()) {
            inst.redefineClasses(defs.toArray(new ClassDefinition[0]));
        }
    }
}
