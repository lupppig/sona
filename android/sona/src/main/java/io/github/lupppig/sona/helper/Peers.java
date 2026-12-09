package io.github.lupppig.sona.helper;

import java.io.BufferedReader;
import java.io.FileReader;
import java.io.IOException;

/**
 * The UID at the other end of a loopback connection, from the kernel's
 * socket tables. Apps may not read them; the shell user may.
 */
final class Peers {
    private Peers() {}

    /**
     * The UID owning the socket on local port clientPort connected to
     * serverPort, or -1 if there is none.
     */
    static int uid(int clientPort, int serverPort) {
        for (String table : new String[]{"/proc/net/tcp", "/proc/net/tcp6"}) {
            try (BufferedReader r = new BufferedReader(new FileReader(table))) {
                int uid = find(r, clientPort, serverPort);
                if (uid >= 0) return uid;
            } catch (IOException e) {
                // Try the other table.
            }
        }
        return -1;
    }

    /**
     * Finds the line of a /proc/net/tcp table whose local port is
     * clientPort and remote port serverPort, and returns its UID.
     */
    static int find(BufferedReader r, int clientPort, int serverPort) throws IOException {
        r.readLine(); // the header
        for (String line; (line = r.readLine()) != null; ) {
            // sl local_address rem_address st tx_queue:rx_queue tr:tm->when retrnsmt uid ...
            String[] f = line.trim().split("\\s+");
            if (f.length < 8) continue;
            if (port(f[1]) == clientPort && port(f[2]) == serverPort) {
                return Integer.parseInt(f[7]);
            }
        }
        return -1;
    }

    private static int port(String address) {
        int colon = address.lastIndexOf(':');
        return colon < 0 ? -1 : Integer.parseInt(address.substring(colon + 1), 16);
    }
}
