// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0
package ai.olivares.client;

import com.sun.net.httpserver.Headers;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpHandler;
import com.sun.net.httpserver.HttpServer;
import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.function.Consumer;

abstract class ClientTestSupport {
    record Seen(String method, String url, Headers headers, byte[] body) {
    }

    final List<Seen> seen = Collections.synchronizedList(new ArrayList<>());
    final List<Long> slept = Collections.synchronizedList(new ArrayList<>());

    // --- harness -------------------------------------------------------------

    HttpServer start(HttpHandler handler) throws IOException {
        HttpServer s = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        s.createContext("/", handler);
        s.start();
        return s;
    }

    Client client(HttpServer s) {
        return client(s, b -> {
        });
    }

    Client client(HttpServer s, Consumer<ClientOptions.Builder> extra) {
        ClientOptions.Builder b = options(s);
        extra.accept(b);
        return new Client(b.build());
    }

    void record(HttpExchange ex) throws IOException {
        String url = ex.getRequestURI().getRawPath();
        String q = ex.getRequestURI().getRawQuery();
        if (q != null) {
            url += "?" + q;
        }
        Headers copy = new Headers();
        copy.putAll(ex.getRequestHeaders());
        seen.add(new Seen(ex.getRequestMethod(), url, copy, ex.getRequestBody().readAllBytes()));
    }

    static void json(HttpExchange ex, int status, String body, String... headers) throws IOException {
        ex.getResponseHeaders().add("Content-Type", "application/json");
        send(ex, status, body, headers);
    }

    static void send(HttpExchange ex, int status, String body, String... headers) throws IOException {
        Headers h = ex.getResponseHeaders();
        for (int i = 0; i + 1 < headers.length; i += 2) {
            h.add(headers[i], headers[i + 1]);
        }
        byte[] b = body.getBytes(StandardCharsets.UTF_8);
        if (b.length == 0) {
            ex.sendResponseHeaders(status, -1);
        } else {
            ex.sendResponseHeaders(status, b.length);
            try (OutputStream os = ex.getResponseBody()) {
                os.write(b);
            }
        }
        ex.close();
    }

    ClientOptions.Builder options(HttpServer s) {
        return ClientOptions.builder()
                .endpoint("http://127.0.0.1:" + s.getAddress().getPort())
                .token("olvk_test_secret")
                .tenant("t-default")
                .retrySleep(slept::add);
    }
}
