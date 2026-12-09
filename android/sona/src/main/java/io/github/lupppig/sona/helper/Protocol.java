package io.github.lupppig.sona.helper;

import android.media.AudioDeviceInfo;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.HashMap;
import java.util.Map;

/**
 * The helper's side of the protocol, described in Go in platform/android.
 * The router sends the whole state with apply, which is parsed here.
 */
final class Protocol {
    /** The protocol version; platform/android's ProtocolVersion. */
    static final int VERSION = 3;

    private Protocol() {}

    /** An output device, by type and address, which stay the same when it reconnects. */
    static final class Output {
        final int type;
        final String address;

        Output(int type, String address) {
            this.type = type;
            this.address = address;
        }

        boolean matches(AudioDeviceInfo d) {
            return d.getType() == type && d.getAddress().equals(address);
        }

        @Override
        public boolean equals(Object o) {
            return o instanceof Output && ((Output) o).type == type && ((Output) o).address.equals(address);
        }

        @Override
        public int hashCode() {
            return type * 31 + address.hashCode();
        }

        @Override
        public String toString() {
            return type + ":" + address;
        }
    }

    /** An apply request: each app's output and gain, by UID. */
    static final class State {
        final Map<Integer, Output> routes = new HashMap<>();
        final Map<Integer, Float> gains = new HashMap<>();
        boolean playTogether;
    }

    static State parseApply(JSONObject req) throws JSONException {
        State s = new State();
        JSONArray apps = req.getJSONArray("apps");
        for (int i = 0; i < apps.length(); i++) {
            JSONObject a = apps.getJSONObject(i);
            int uid = a.getInt("uid");
            JSONObject out = a.optJSONObject("output");
            if (out != null) s.routes.put(uid, new Output(out.getInt("type"), out.getString("address")));
            float g = Math.max(0f, Math.min(1f, (float) a.optDouble("gain", 1.0)));
            if (g != 1f) s.gains.put(uid, g);
        }
        s.playTogether = req.optBoolean("playTogether");
        return s;
    }
}
