package com.wzmwayne.openwebktv.tv;

import android.os.Handler;
import android.os.Looper;

import java.io.BufferedReader;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.net.HttpURLConnection;
import java.net.Inet4Address;
import java.net.InetAddress;
import java.net.InterfaceAddress;
import java.net.NetworkInterface;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Comparator;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.atomic.AtomicInteger;

/** 扫描本机所在 IPv4 /24 局域网内的 OPENwebKTV 服务端（默认端口 6780）。 */
public final class ServerScanner {
    public static final int DEFAULT_PORT = 6780;

    public static final class Server {
        public final String host;
        public final int port;

        public Server(String host, int port) {
            this.host = host;
            this.port = port;
        }

        public String url() {
            return "http://" + host + ":" + port;
        }

        public String mvUrl() {
            return url() + "/mv/";
        }

        @Override
        public String toString() {
            return url();
        }
    }

    public interface Listener {
        void onProgress(List<Server> servers, int scanned, int total);

        void onComplete(List<Server> servers);
    }

    private final Handler mainHandler = new Handler(Looper.getMainLooper());
    private final AtomicInteger generation = new AtomicInteger();
    private volatile boolean scanning;
    private ExecutorService executor;

    public boolean isScanning() {
        return scanning;
    }

    public void scan(final Listener listener) {
        cancel();
        final int gen = generation.incrementAndGet();
        final List<String> hosts = localHosts();
        final int total = hosts.size();
        final List<Server> servers = Collections.synchronizedList(new ArrayList<Server>());
        final AtomicInteger scanned = new AtomicInteger();
        final AtomicInteger remaining = new AtomicInteger(total);
        scanning = true;
        if (total == 0) {
            scanning = false;
            mainHandler.post(new Runnable() {
                @Override
                public void run() {
                    if (generation.get() == gen) listener.onComplete(new ArrayList<Server>());
                }
            });
            return;
        }
        executor = Executors.newFixedThreadPool(Math.min(32, Math.max(8, total)));
        for (final String host : hosts) {
            executor.execute(new Runnable() {
                @Override
                public void run() {
                    if (generation.get() != gen) return;
                    Server found = probe(host);
                    if (found != null) {
                        servers.add(found);
                    }
                    int current = scanned.incrementAndGet();
                    final boolean done = remaining.decrementAndGet() == 0;
                    if (done) scanning = false;
                    final List<Server> snapshot = snapshot(servers);
                    final boolean shouldPost = done || found != null || current % 8 == 0;
                    if (shouldPost) {
                        mainHandler.post(new Runnable() {
                            @Override
                            public void run() {
                                if (generation.get() != gen) return;
                                if (done) listener.onComplete(snapshot);
                                else listener.onProgress(snapshot, current, total);
                            }
                        });
                    }
                }
            });
        }
        executor.shutdown();
    }

    public void cancel() {
        generation.incrementAndGet();
        scanning = false;
        if (executor != null) {
            executor.shutdownNow();
            executor = null;
        }
    }

    private static List<String> localHosts() {
        Set<String> out = new LinkedHashSet<String>();
        try {
            for (NetworkInterface ni : Collections.list(NetworkInterface.getNetworkInterfaces())) {
                if (!ni.isUp() || ni.isLoopback()) continue;
                for (InterfaceAddress ia : ni.getInterfaceAddresses()) {
                    InetAddress address = ia.getAddress();
                    if (!(address instanceof Inet4Address) || address.isLoopbackAddress() || !address.isSiteLocalAddress()) continue;
                    byte[] bytes = address.getAddress();
                    if (bytes == null || bytes.length != 4) continue;
                    for (int last = 1; last < 255; last++) {
                        out.add((bytes[0] & 0xff) + "." + (bytes[1] & 0xff) + "." + (bytes[2] & 0xff) + "." + last);
                    }
                }
            }
        } catch (Exception ignored) {
            // 没有可用的局域网接口时，返回空列表。
        }
        return new ArrayList<String>(out);
    }

    private static Server probe(String host) {
        HttpURLConnection connection = null;
        try {
            URL url = new URL("http://" + host + ":" + DEFAULT_PORT + "/healthz");
            connection = (HttpURLConnection) url.openConnection();
            connection.setConnectTimeout(400);
            connection.setReadTimeout(450);
            connection.setInstanceFollowRedirects(false);
            connection.setRequestMethod("GET");
            connection.setUseCaches(false);
            connection.setRequestProperty("Connection", "close");
            connection.setRequestProperty("User-Agent", "OPENwebKTV-TV/1.0");
            if (connection.getResponseCode() != 200) return null;
            StringBuilder body = new StringBuilder();
            try (InputStream in = connection.getInputStream();
                 BufferedReader reader = new BufferedReader(new InputStreamReader(in, StandardCharsets.UTF_8))) {
                String line;
                while ((line = reader.readLine()) != null && body.length() < 2048) {
                    body.append(line);
                }
            }
            if (body.toString().contains("\"ok\":true")) {
                return new Server(host, DEFAULT_PORT);
            }
        } catch (Exception ignored) {
            // 连接超时、拒绝连接或非 OPENwebKTV 服务端，继续扫描其他地址。
        } finally {
            if (connection != null) connection.disconnect();
        }
        return null;
    }

    private static List<Server> snapshot(List<Server> servers) {
        List<Server> copy = new ArrayList<Server>();
        synchronized (servers) {
            copy.addAll(servers);
        }
        Collections.sort(copy, new Comparator<Server>() {
            @Override
            public int compare(Server a, Server b) {
                long ka = ipKey(a.host);
                long kb = ipKey(b.host);
                return ka < kb ? -1 : (ka > kb ? 1 : 0);
            }
        });
        return copy;
    }

    private static long ipKey(String host) {
        try {
            String[] parts = host.split("\\.");
            long value = 0;
            for (int i = 0; i < 4; i++) {
                value = (value << 8) | (Integer.parseInt(parts[i]) & 0xff);
            }
            return value;
        } catch (Exception ignored) {
            return 0;
        }
    }
}
