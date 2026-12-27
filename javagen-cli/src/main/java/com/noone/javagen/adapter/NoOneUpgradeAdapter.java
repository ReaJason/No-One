package com.noone.javagen.adapter;

import org.apache.coyote.Adapter;
import org.apache.coyote.Processor;
import org.apache.coyote.Request;
import org.apache.coyote.UpgradeProtocol;
import org.apache.coyote.http11.AbstractHttp11Protocol;
import org.apache.coyote.http11.upgrade.InternalHttpUpgradeHandler;
import org.apache.coyote.http11.upgrade.UpgradeInfo;
import org.apache.tomcat.util.net.AbstractEndpoint;
import org.apache.tomcat.util.net.SSLSupport;
import org.apache.tomcat.util.net.SocketEvent;
import org.apache.tomcat.util.net.SocketWrapperBase;

import javax.servlet.http.WebConnection;
import java.io.ByteArrayOutputStream;
import java.io.EOFException;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.ByteBuffer;

public class NoOneUpgradeAdapter extends NoOneAdapterBase implements UpgradeProtocol, InternalHttpUpgradeHandler {

    private volatile SocketWrapperBase socketWrapper;
    private final ByteArrayOutputStream readBuffer = new ByteArrayOutputStream();

    public NoOneUpgradeAdapter() {
        super();
    }

    @Override
    public String getHttpUpgradeName(boolean isSSLEnabled) {
        return getClass().getName();
    }

    @Override
    public byte[] getAlpnIdentifier() {
        return null;
    }

    @Override
    public String getAlpnName() {
        return null;
    }

    @Override
    public Processor getProcessor(SocketWrapperBase<?> socketWrapper, Adapter adapter) {
        return null;
    }

    @Override
    public InternalHttpUpgradeHandler getInternalUpgradeHandler(
            SocketWrapperBase<?> socketWrapper, Adapter adapter, Request request) {
        try {
            NoOneUpgradeAdapter handler = (NoOneUpgradeAdapter) getClass().getConstructor(new Class[0]).newInstance(new Object[0]);
            handler.setSocketWrapper(socketWrapper);
            return handler;
        } catch (Throwable ignored) {
            return this;
        }
    }

    @Override
    public boolean accept(Request request) {
        if (request == null) return false;
        String[] rules = cfgReqMatchRules();
        if (rules != null && rules.length >= 4) {
            for (int i = 0; i + 3 < rules.length; i += 4) {
                String loc = rules[i] == null ? "" : rules[i].toLowerCase();
                String name = rules[i + 1];
                String op = rules[i + 2] == null ? "exact" : rules[i + 2].toLowerCase();
                String expected = rules[i + 3] == null ? "" : rules[i + 3];
                if (!matchCoyoteRule(request, loc, name, op, expected)) {
                    return false;
                }
            }
            return true;
        }
        String mode = cfgTrafficMode();
        if ("none".equalsIgnoreCase(mode)) {
            return true;
        }
        String name = cfgTrafficName;
        String expected = cfgTrafficValue;
        if ("header".equals(mode)) {
            if (name == null || name.length() == 0) return false;
            String actual = request.getHeader(name);
            if (actual == null) return false;
            return expected == null || expected.length() == 0 || actual.indexOf(expected) >= 0;
        }
        if ("req_param".equals(mode)) {
            if (name == null || name.length() == 0) return false;
            String query = request.queryString() == null ? null : request.queryString().toString();
            if (query == null) return false;
            String actual = queryValue(query, name);
            return actual != null && (expected == null || expected.length() == 0 || expected.equals(actual));
        }
        return false;
    }

    private static boolean matchCoyoteRule(Request request, String loc, String name, String op, String expected) {
        if ("header".equals(loc)) {
            return matchValue(request.getHeader(name), op, expected);
        }
        if ("query".equals(loc)) {
            String query = request.queryString() == null ? null : request.queryString().toString();
            return matchValue(queryValue(query, name), op, expected);
        }
        if ("path".equals(loc)) {
            String uri = request.requestURI() == null ? null : request.requestURI().toString();
            return matchValue(uri, op, expected);
        }
        if ("content_type".equals(loc)) {
            return matchValue(request.getContentType(), op, expected);
        }
        if ("cookie".equals(loc)) {
            String cookieHdr = request.getHeader("Cookie");
            if (cookieHdr == null || name == null) return false;
            String[] parts = cookieHdr.split(";");
            for (int i = 0; i < parts.length; i++) {
                String p = parts[i].trim();
                int eq = p.indexOf('=');
                if (eq > 0 && name.equals(p.substring(0, eq).trim())) {
                    if (matchValue(p.substring(eq + 1).trim(), op, expected)) return true;
                }
            }
            return false;
        }
        return false;
    }

    @Override
    public void setHttp11Protocol(AbstractHttp11Protocol<?> protocol) {
    }

    @Override
    public void setSocketWrapper(SocketWrapperBase<?> wrapper) {
        this.socketWrapper = wrapper;
    }

    @Override
    public void setSslSupport(SSLSupport sslSupport) {
    }

    @Override
    public void pause() {
    }

    @Override
    public void timeoutAsync(long now) {
    }

    @Override
    public UpgradeInfo getUpgradeInfo() {
        return null;
    }

    @Override
    public AbstractEndpoint.Handler.SocketState upgradeDispatch(SocketEvent status) {
        if (status == SocketEvent.DISCONNECT || status == SocketEvent.ERROR || status == SocketEvent.TIMEOUT) {
            return AbstractEndpoint.Handler.SocketState.CLOSED;
        }
        SocketWrapperBase wrapper = this.socketWrapper;
        if (wrapper == null) {
            return AbstractEndpoint.Handler.SocketState.CLOSED;
        }
        try {
            byte[] chunk = new byte[8192];
            while (true) {
                int n = wrapper.read(false, chunk, 0, chunk.length);
                if (n <= 0) break;
                if (readBuffer.size() + n > NN_MAX_FRAME_SIZE + 4) {
                    return AbstractEndpoint.Handler.SocketState.CLOSED;
                }
                readBuffer.write(chunk, 0, n);
            }
            byte[] pending = readBuffer.toByteArray();
            if (pending.length >= 4) {
                int declaredLen = ((pending[0] & 0xFF) << 24) | ((pending[1] & 0xFF) << 16)
                        | ((pending[2] & 0xFF) << 8) | (pending[3] & 0xFF);
                if (declaredLen >= NN_MIN_FRAME_SIZE && declaredLen <= NN_MAX_FRAME_SIZE
                        && pending.length >= 4 + declaredLen) {
                    byte[] frame = new byte[declaredLen];
                    System.arraycopy(pending, 4, frame, 0, declaredLen);
                    readBuffer.reset();
                    if (pending.length > 4 + declaredLen) {
                        readBuffer.write(pending, 4 + declaredLen, pending.length - 4 - declaredLen);
                    }
                    byte[] resp = dispatchUpgradeFrame(frame);
                    if (resp != null) {
                        writeFramed(wrapper, resp);
                    }
                } else if (pending.length >= NN_MIN_FRAME_SIZE) {
                    int rawLen = (((pending[5] & 0xFF) << 16) | ((pending[6] & 0xFF) << 8) | (pending[7] & 0xFF)) + 64;
                    if (rawLen >= NN_MIN_FRAME_SIZE && rawLen <= NN_MAX_FRAME_SIZE && pending.length >= rawLen) {
                        byte[] frame = new byte[rawLen];
                        System.arraycopy(pending, 0, frame, 0, rawLen);
                        readBuffer.reset();
                        if (pending.length > rawLen) {
                            readBuffer.write(pending, rawLen, pending.length - rawLen);
                        }
                        byte[] resp = dispatchUpgradeFrame(frame);
                        if (resp != null) {
                            wrapper.write(true, ByteBuffer.wrap(resp));
                            wrapper.flush(true);
                        }
                    }
                }
            }
            return AbstractEndpoint.Handler.SocketState.UPGRADED;
        } catch (EOFException eof) {
            return AbstractEndpoint.Handler.SocketState.CLOSED;
        } catch (Throwable ignored) {
            return AbstractEndpoint.Handler.SocketState.CLOSED;
        }
    }

    @Override
    public void init(WebConnection wc) {
        if (wc == null) return;
        try {
            InputStream in = wc.getInputStream();
            OutputStream out = wc.getOutputStream();
            byte[] lenHdr = new byte[4];
            while (readExact(in, lenHdr, 4)) {
                int len = ((lenHdr[0] & 0xFF) << 24) | ((lenHdr[1] & 0xFF) << 16)
                        | ((lenHdr[2] & 0xFF) << 8) | (lenHdr[3] & 0xFF);
                if (len < NN_MIN_FRAME_SIZE || len > NN_MAX_FRAME_SIZE) break;
                byte[] frame = new byte[len];
                if (!readExact(in, frame, len)) break;
                byte[] resp = dispatchUpgradeFrame(frame);
                if (resp != null) {
                    out.write(new byte[]{
                            (byte) (resp.length >>> 24),
                            (byte) (resp.length >>> 16),
                            (byte) (resp.length >>> 8),
                            (byte) resp.length
                    });
                    out.write(resp);
                    out.flush();
                }
            }
        } catch (Throwable ignored) {
        }
    }

    private byte[] dispatchUpgradeFrame(byte[] frame) {
        try {
            Object conn = getConnector();
            if (conn == null || (frame[3] & 0x20) != 0) {
                return handleBootstrapFrame(frame, this, cfgPskHex(), cfgSiteBaseIdHex(), cfgRuntimeFlags());
            }
            byte[][] holder = new byte[1][];
            conn.equals(new Object[]{"frame", frame, holder,
                    Integer.valueOf((int) (System.currentTimeMillis() / 1000L))});
            return holder[0];
        } catch (Exception ignored) {
            return null;
        }
    }

    private static void writeFramed(SocketWrapperBase wrapper, byte[] resp) throws Exception {
        byte[] packet = new byte[4 + resp.length];
        packet[0] = (byte) (resp.length >>> 24);
        packet[1] = (byte) (resp.length >>> 16);
        packet[2] = (byte) (resp.length >>> 8);
        packet[3] = (byte) resp.length;
        System.arraycopy(resp, 0, packet, 4, resp.length);
        wrapper.write(true, ByteBuffer.wrap(packet));
        wrapper.flush(true);
    }

    private static boolean readExact(InputStream in, byte[] dst, int len) throws Exception {
        int off = 0;
        while (off < len) {
            int n = in.read(dst, off, len - off);
            if (n < 0) return false;
            off += n;
        }
        return true;
    }

    @Override
    public void destroy() {
        readBuffer.reset();
        this.socketWrapper = null;
    }
}
