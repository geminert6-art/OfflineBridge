package org.offlinebridge.app;

import java.net.URLConnection;

/** Bounded local waits matched to the engine's explicitly reviewed work.
 * A missing response never establishes that an approved mutation failed. */
final class LocalActionDeadline {
    static final int DEFAULT_MS=45000, COMPARE_MS=330000, WRITE_MS=630000;
    static int forAction(String action) {
        if(action==null)return DEFAULT_MS;
        switch(action) {
            case "previewSync": case "reviewIncoming": case "applySync": return COMPARE_MS;
            case "commitIncoming": case "restoreVersion": return WRITE_MS;
            default: return DEFAULT_MS;
        }
    }
    static void configure(URLConnection connection,String action) {
        connection.setReadTimeout(forAction(action));
    }
    static boolean uncertainMutation(String action) {
        return "applySync".equals(action)||"commitIncoming".equals(action)||"restoreVersion".equals(action)
                ||"send".equals(action)||"accept".equals(action);
    }
    static String timeoutMessage(String action) {
        return uncertainMutation(action)
                ?"The reviewed action's result is uncertain. Check Activity or the current folder and retained versions before retrying."
                :"The local operation is taking too long. Reopen to make a fresh review.";
    }
}
