package com.noone.javagen;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.lang.reflect.Constructor;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationHandler;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Proxy;
import java.net.Socket;
import java.net.SocketTimeoutException;
import java.nio.ByteBuffer;
import java.nio.channels.ByteChannel;
import java.nio.charset.Charset;
import java.security.MessageDigest;
import java.util.HashMap;
import java.util.IdentityHashMap;
import java.util.Map;

public class JettyRawWsHelper implements Runnable, InvocationHandler {

    private static final String GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11";
    private static final Charset UTF8 = Charset.forName("UTF-8");
    private static final int MAX_MESSAGE_SIZE = 50 * 1024 * 1024;
    private static final int OP_CONT = 0x0;
    private static final int OP_TEXT = 0x1;
    private static final int OP_BINARY = 0x2;
    private static final int OP_CLOSE = 0x8;
    private static final int OP_PING = 0x9;
    private static final int OP_PONG = 0xA;
    private static final int READ_POLL_TIMEOUT = 5000;
    private static final int IO_BUFFER_SIZE = 8192;
    private static final int MODE_NONE = 0;
    private static final int MODE_SOCKET = 1;
    private static final int MODE_BUFFER = 2;
    private static final int MODE_BYTE_BUFFER = 3;

    private int wireMode = MODE_NONE;
    private final byte[] singleByte = new byte[1];
    private byte[] pending;
    private int pendingIndex;

    private Socket socket;
    private InputStream input;
    private OutputStream output;

    private Object endPoint;
    private Method endpointFill;
    private Method endpointFlush;
    private Method endpointWrite;
    private Method endpointFillInterested;
    private Method endpointClose;
    private Method endpointBlockReadable;
    private Method endpointBlockWritable;

    // Separate IndirectNIOBuffer instances prevent concurrent reader (frameLoop) and
    // writer (mux sender thread) corruption on Jetty 6/7/8 NIO endpoints.
    private Object nativeReadBuffer;
    private Object nativeWriteBuffer;
    private Method bufferGet;
    private Method bufferPut;
    private Method bufferClear;
    private Method bufferLength;

    private ByteBuffer readBuffer;
    private Class callbackClass;
    private Object callbackInvocationType;
    private Object httpChannel;
    private Object coreRequest;

    private final Object writeLock = new Object();
    private final Map callbacks = new IdentityHashMap();
    private volatile boolean closed;

    private Object shell;
    private Method onStart;
    private Method onReadBinary;
    private Method onReadText;
    private Method onDisconnect;

    private InputStream pumpInput;
    private Map attributes;
    private boolean hijacked;

    public JettyRawWsHelper() {
    }

    @Override
    public boolean equals(Object obj) {
        if (!(obj instanceof Object[])) {
            return false;
        }
        Object[] args = (Object[]) obj;
        if (args.length != 3) {
            return false;
        }
        try {
            return connect(args[0], args[1], args[2]);
        } catch (Throwable ignored) {
            return hijacked;
        }
    }

    private boolean connect(Object request, Object response, Object shellObject) throws Exception {
        Object key = invoke(request, "getHeader", new Class[]{String.class}, new Object[]{"Sec-WebSocket-Key"});
        Object method = invoke(request, "getMethod", new Class[0], null);
        if (!(key instanceof String) || !"GET".equalsIgnoreCase(String.valueOf(method))) {
            return false;
        }
        String accept = acceptKey((String) key);
        if (accept == null) {
            return false;
        }
        Object ep = locateEndPoint(request, 0);
        if (ep == null || !initWire(ep)) {
            return false;
        }
        drainHttpBuffers();
        this.shell = shellObject;
        this.onStart = findMethod(shellObject, "onStart", new Class[]{Object.class});
        this.onReadBinary = findMethod(shellObject, "onReadBinary", new Class[]{Object.class, byte[].class});
        this.onReadText = findMethod(shellObject, "onReadText", new Class[]{Object.class, String.class});
        this.onDisconnect = findMethod(shellObject, "onDisconnect", new Class[]{Object.class});
        this.hijacked = true;
        try {
            writeHandshake(accept);
        } catch (Throwable t) {
            suppressContainerResponse();
            closeConnection();
            return true;
        }
        invokeQuietly(this.onStart, this.shell, new Object[]{this});
        try {
            frameLoop();
        } finally {
            invokeQuietly(this.onDisconnect, this.shell, new Object[]{this});
            closeConnection();
        }
        return true;
    }

    private Object locateEndPoint(Object target, int depth) {
        if (target == null || depth > 8) {
            return null;
        }
        if (isEndPoint(target)) {
            return target;
        }
        if (this.coreRequest == null
                && (hasMethod(target, "setHandled", new Class[]{Boolean.TYPE})
                || (hasMethod(target, "getConnectionMetaData", new Class[0])
                && hasMethod(target, "fail", new Class[]{Throwable.class})))) {
            this.coreRequest = target;
        }
        String[] names = new String[]{
                "_endp", "_endPoint", "_channel", "_servletChannel",
                "_servletContextRequest", "_connection", "_request", "request", "_connectionMetaData"
        };
        for (int i = 0; i < names.length; i++) {
            Object value = getField(target, names[i]);
            if (value == null) {
                continue;
            }
            if (isEndPoint(value)) {
                return value;
            }
            if (this.httpChannel == null && value.getClass().getName().indexOf("HttpChannel") >= 0) {
                this.httpChannel = value;
            }
            Object found = locateEndPoint(value, depth + 1);
            if (found != null) {
                return found;
            }
        }
        Object channel = invoke(target, "getHttpChannel", new Class[0], null);
        if (channel != null) {
            if (this.httpChannel == null) {
                this.httpChannel = channel;
            }
            Object found = locateEndPoint(channel, depth + 1);
            if (found != null) {
                return found;
            }
        }
        Object metaData = invoke(target, "getConnectionMetaData", new Class[0], null);
        if (metaData != null) {
            Object found = locateEndPoint(metaData, depth + 1);
            if (found != null) {
                return found;
            }
        }
        return null;
    }

    private boolean initWire(Object ep) {
        Method fill = findNamedMethod(ep, "fill", 1);
        if (fill == null) {
            return false;
        }
        Class parameterType = fill.getParameterTypes()[0];
        if (parameterType == ByteBuffer.class) {
            return initByteBufferEndpoint(ep, fill);
        }
        Object transport = invoke(ep, "getTransport", new Class[0], null);
        if (transport instanceof Socket) {
            return initSocket(ep, (Socket) transport);
        }
        return initNativeEndpoint(ep, fill, parameterType);
    }

    private boolean initSocket(Object ep, Socket sock) {
        try {
            sock.setSoTimeout(READ_POLL_TIMEOUT);
            sock.setTcpNoDelay(true);
            this.input = sock.getInputStream();
            this.output = sock.getOutputStream();
        } catch (Throwable t) {
            return false;
        }
        this.socket = sock;
        this.endPoint = ep;
        this.endpointClose = findMethod(ep, "close", new Class[0]);
        this.wireMode = MODE_SOCKET;
        return true;
    }

    private boolean initNativeEndpoint(Object ep, Method fill, Class bufferType) {
        Object transport = invoke(ep, "getTransport", new Class[0], null);
        if (!(transport instanceof ByteChannel)) {
            return false;
        }
        String prefix = ep.getClass().getName().startsWith("org.mortbay.") ? "org.mortbay" : "org.eclipse.jetty";
        Object readBuf;
        Object writeBuf;
        Method get;
        Method put;
        Method clear;
        Method length;
        try {
            Class bufferClass = Class.forName(prefix + ".io.nio.IndirectNIOBuffer", true, ep.getClass().getClassLoader());
            Constructor constructor = bufferClass.getConstructor(new Class[]{Integer.TYPE});
            readBuf = constructor.newInstance(new Object[]{Integer.valueOf(IO_BUFFER_SIZE)});
            writeBuf = constructor.newInstance(new Object[]{Integer.valueOf(IO_BUFFER_SIZE)});
            get = bufferClass.getMethod("get", new Class[]{byte[].class, Integer.TYPE, Integer.TYPE});
            put = bufferClass.getMethod("put", new Class[]{byte[].class, Integer.TYPE, Integer.TYPE});
            clear = bufferClass.getMethod("clear", new Class[0]);
            length = bufferClass.getMethod("length", new Class[0]);
        } catch (Throwable t) {
            return false;
        }
        Method flush = findMethod(ep, "flush", new Class[]{bufferType});
        Method close = findMethod(ep, "close", new Class[0]);
        if (flush == null || close == null) {
            return false;
        }
        this.endPoint = ep;
        this.endpointFill = fill;
        this.endpointFlush = flush;
        this.endpointBlockReadable = findMethod(ep, "blockReadable", new Class[]{Long.TYPE});
        this.endpointBlockWritable = findMethod(ep, "blockWritable", new Class[]{Long.TYPE});
        this.endpointClose = close;
        this.nativeReadBuffer = readBuf;
        this.nativeWriteBuffer = writeBuf;
        this.bufferGet = get;
        this.bufferPut = put;
        this.bufferClear = clear;
        this.bufferLength = length;
        setIdleTimeout(ep);
        this.wireMode = MODE_BUFFER;
        return true;
    }

    private boolean initByteBufferEndpoint(Object ep, Method fill) {
        try {
            this.callbackClass = Class.forName("org.eclipse.jetty.util.Callback", false, ep.getClass().getClassLoader());
            try {
                Method getInvocationType = this.callbackClass.getMethod("getInvocationType", new Class[0]);
                this.callbackInvocationType = getInvocationType.getReturnType().getField("BLOCKING").get(null);
            } catch (NoSuchMethodException ignored) {
                this.callbackInvocationType = null;
            }
        } catch (Throwable t) {
            return false;
        }
        Method fillInterested = findMethod(ep, "fillInterested", new Class[]{this.callbackClass});
        Method write = findWriteMethod(ep);
        Method close = findMethod(ep, "close", new Class[0]);
        if (fillInterested == null || write == null || close == null) {
            return false;
        }
        this.endPoint = ep;
        this.endpointFill = fill;
        this.endpointFillInterested = fillInterested;
        this.endpointWrite = write;
        this.endpointClose = close;
        setIdleTimeout(ep);
        this.readBuffer = ByteBuffer.allocate(IO_BUFFER_SIZE);
        this.readBuffer.limit(0);
        this.wireMode = MODE_BYTE_BUFFER;
        return true;
    }

    private static Method findWriteMethod(Object target) {
        Method[] methods = target.getClass().getMethods();
        for (int i = 0; i < methods.length; i++) {
            Method method = methods[i];
            if (!"write".equals(method.getName())) {
                continue;
            }
            Class[] parameterTypes = method.getParameterTypes();
            if (parameterTypes.length == 2
                    && parameterTypes[0].getName().equals("org.eclipse.jetty.util.Callback")
                    && parameterTypes[1] == ByteBuffer[].class) {
                return method;
            }
        }
        return null;
    }

    private static void setIdleTimeout(Object ep) {
        try {
            ep.getClass().getMethod("setIdleTimeout", new Class[]{Long.TYPE}).invoke(ep, new Object[]{Long.valueOf(0L)});
            return;
        } catch (Throwable ignored) {
        }
        try {
            ep.getClass().getMethod("setMaxIdleTime", new Class[]{Integer.TYPE}).invoke(ep, new Object[]{Integer.valueOf(0)});
        } catch (Throwable ignored) {
        }
    }

    private void drainHttpBuffers() {
        try {
            Object connection = currentHttpConnection();
            if (connection == null) {
                return;
            }
            Method onUpgradeFrom = findMethod(connection, "onUpgradeFrom", new Class[0]);
            if (onUpgradeFrom != null) {
                Object unconsumed = invoke(connection, "onUpgradeFrom", new Class[0], null);
                if (unconsumed instanceof ByteBuffer) {
                    appendByteBuffer((ByteBuffer) unconsumed);
                }
                return;
            }
            Object parser = invoke(connection, "getParser", new Class[0], null);
            Object header = getField(parser, "_header");
            if (header == null) {
                header = getField(parser, "_buffer");
            }
            appendNativeBuffer(header);
        } catch (Throwable ignored) {
        }
    }

    private Object currentHttpConnection() {
        String[] classNames = new String[]{
                "org.eclipse.jetty.server.HttpConnection",
                "org.eclipse.jetty.server.internal.HttpConnection",
                "org.eclipse.jetty.server.AbstractHttpConnection",
                "org.mortbay.jetty.HttpConnection"
        };
        ClassLoader loader = getClass().getClassLoader();
        for (int i = 0; i < classNames.length; i++) {
            try {
                Class clazz = Class.forName(classNames[i], false, loader);
                Method current = clazz.getMethod("getCurrentConnection", new Class[0]);
                Object connection = current.invoke(null, new Object[0]);
                if (connection != null) {
                    return connection;
                }
            } catch (Throwable ignored) {
            }
        }
        return null;
    }

    private void appendByteBuffer(ByteBuffer buffer) {
        if (buffer == null || !buffer.hasRemaining()) {
            return;
        }
        byte[] data = new byte[buffer.remaining()];
        buffer.get(data);
        appendPending(data, 0, data.length);
    }

    private void appendNativeBuffer(Object buffer) {
        if (buffer == null) {
            return;
        }
        Object length = invoke(buffer, "length", new Class[0], null);
        if (!(length instanceof Integer) || ((Integer) length).intValue() <= 0) {
            return;
        }
        int size = ((Integer) length).intValue();
        byte[] data = new byte[size];
        try {
            Method get = buffer.getClass().getMethod("get", new Class[]{byte[].class, Integer.TYPE, Integer.TYPE});
            Object count = get.invoke(buffer, new Object[]{data, Integer.valueOf(0), Integer.valueOf(size)});
            if (count instanceof Integer) {
                int read = ((Integer) count).intValue();
                int offset = read > 0 && data[0] == '\n' ? 1 : 0;
                appendPending(data, offset, read - offset);
            }
        } catch (Throwable ignored) {
        }
    }

    private void appendPending(byte[] data, int offset, int size) {
        if (data == null || size <= 0) {
            return;
        }
        if (offset < 0) {
            offset = 0;
        }
        if (size > data.length - offset) {
            size = data.length - offset;
        }
        int left = this.pending == null ? 0 : this.pending.length - this.pendingIndex;
        byte[] merged = new byte[left + size];
        if (left > 0) {
            System.arraycopy(this.pending, this.pendingIndex, merged, 0, left);
        }
        System.arraycopy(data, offset, merged, left, size);
        this.pending = merged;
        this.pendingIndex = 0;
    }

    private int readWire(byte[] buffer, int offset, int length) throws IOException {
        if (length <= 0) {
            return 0;
        }
        if (this.pending != null && this.pendingIndex < this.pending.length) {
            int count = this.pending.length - this.pendingIndex;
            if (count > length) {
                count = length;
            }
            System.arraycopy(this.pending, this.pendingIndex, buffer, offset, count);
            this.pendingIndex += count;
            if (this.pendingIndex >= this.pending.length) {
                this.pending = null;
                this.pendingIndex = 0;
            }
            return count;
        }
        if (this.wireMode == MODE_SOCKET) {
            try {
                if (length == 1) {
                    byte[] data = new byte[IO_BUFFER_SIZE];
                    int count = this.input.read(data, 0, data.length);
                    if (count <= 0) {
                        return count;
                    }
                    byte[] filled = new byte[count];
                    System.arraycopy(data, 0, filled, 0, count);
                    this.pending = filled;
                    this.pendingIndex = 0;
                    return readWire(buffer, offset, length);
                }
                return this.input.read(buffer, offset, length);
            } catch (SocketTimeoutException e) {
                return 0;
            }
        }
        if (this.wireMode == MODE_BUFFER) {
            return readNative(buffer, offset, length);
        }
        if (this.wireMode == MODE_BYTE_BUFFER) {
            return readByteBuffer(buffer, offset, length);
        }
        return -1;
    }

    private int readWireByte() throws IOException {
        while (!this.closed) {
            int count = readWire(this.singleByte, 0, 1);
            if (count > 0) {
                return this.singleByte[0] & 0xFF;
            }
            if (count < 0) {
                return -1;
            }
        }
        return -1;
    }

    private void readFully(byte[] buffer, int offset, int length) throws IOException {
        int read = 0;
        while (read < length) {
            int count = readWire(buffer, offset + read, length - read);
            if (count < 0) {
                throw new IOException("unexpected EOF");
            }
            if (count == 0) {
                if (this.closed) {
                    throw new IOException("connection closed");
                }
                continue;
            }
            read += count;
        }
    }

    private byte[] readMaskedPayload(long length, byte[] mask) throws IOException {
        int total = (int) length;
        int chunkSize = Math.min(total, IO_BUFFER_SIZE);
        ByteArrayOutputStream out = new ByteArrayOutputStream(chunkSize);
        byte[] chunk = new byte[chunkSize];
        for (int received = 0; received < total; ) {
            int n = Math.min(chunkSize, total - received);
            readFully(chunk, 0, n);
            for (int i = 0; i < n; i++) {
                chunk[i] = (byte) (chunk[i] ^ mask[(received + i) % 4]);
            }
            out.write(chunk, 0, n);
            received += n;
        }
        return out.toByteArray();
    }

    private int readNative(byte[] buffer, int offset, int length) throws IOException {
        while (!this.closed) {
            int count = invokeInt(this.endpointFill, this.endPoint, new Object[]{this.nativeReadBuffer});
            if (count > 0) {
                byte[] data = new byte[count];
                try {
                    this.bufferGet.invoke(this.nativeReadBuffer, new Object[]{data, Integer.valueOf(0), Integer.valueOf(count)});
                } catch (Throwable t) {
                    throw new IOException("buffer get failed: " + t);
                } finally {
                    try {
                        this.bufferClear.invoke(this.nativeReadBuffer, new Object[0]);
                    } catch (Throwable ignored) {
                    }
                }
                this.pending = data;
                this.pendingIndex = 0;
                return readWire(buffer, offset, length);
            }
            if (count < 0) {
                return -1;
            }
            if (this.endpointBlockReadable != null) {
                try {
                    this.endpointBlockReadable.invoke(this.endPoint, new Object[]{Long.valueOf(READ_POLL_TIMEOUT)});
                } catch (Throwable ignored) {
                }
                continue;
            }
            sleepQuietly();
        }
        return -1;
    }

    private int readByteBuffer(byte[] buffer, int offset, int length) throws IOException {
        while (!this.closed) {
            int count = invokeInt(this.endpointFill, this.endPoint, new Object[]{this.readBuffer});
            if (count > 0) {
                byte[] data = new byte[count];
                this.readBuffer.get(data, 0, count);
                this.pending = data;
                this.pendingIndex = 0;
                return readWire(buffer, offset, length);
            }
            if (count < 0) {
                return -1;
            }
            awaitReadable();
        }
        return -1;
    }

    private void awaitReadable() throws IOException {
        Object[] state = newState();
        try {
            Object callback = newCallback(state);
            this.endpointFillInterested.invoke(this.endPoint, new Object[]{callback});
        } catch (Throwable t) {
            sleepQuietly();
            return;
        }
        while (!isDone(state) && !this.closed) {
            await(state, READ_POLL_TIMEOUT);
        }
    }

    private void writeWire(byte[] data, int offset, int length) throws IOException {
        if (length <= 0) {
            return;
        }
        if (this.wireMode == MODE_SOCKET) {
            this.output.write(data, offset, length);
            return;
        }
        if (this.wireMode == MODE_BUFFER) {
            writeNative(data, offset, length);
            return;
        }
        if (this.wireMode == MODE_BYTE_BUFFER) {
            writeByteBuffer(data, offset, length);
        }
    }

    private void writeNative(byte[] data, int offset, int length) throws IOException {
        int position = offset;
        for (int remaining = length; remaining > 0; ) {
            int chunk = Math.min(remaining, IO_BUFFER_SIZE);
            try {
                this.bufferClear.invoke(this.nativeWriteBuffer, new Object[0]);
                this.bufferPut.invoke(this.nativeWriteBuffer, new Object[]{data, Integer.valueOf(position), Integer.valueOf(chunk)});
            } catch (Throwable t) {
                throw new IOException("buffer put failed: " + t);
            }
            while (true) {
                if (this.closed) {
                    throw new IOException("connection closed");
                }
                int count = invokeInt(this.endpointFlush, this.endPoint, new Object[]{this.nativeWriteBuffer});
                if (count < 0) {
                    throw new IOException("connection closed");
                }
                if (invokeIntQuietly(this.bufferLength, this.nativeWriteBuffer) <= 0) {
                    break;
                }
                if (this.endpointBlockWritable != null) {
                    try {
                        this.endpointBlockWritable.invoke(this.endPoint, new Object[]{Long.valueOf(READ_POLL_TIMEOUT)});
                    } catch (Throwable ignored) {
                    }
                    continue;
                }
                sleepQuietly();
            }
            position += chunk;
            remaining -= chunk;
        }
    }

    private void writeByteBuffer(byte[] data, int offset, int length) throws IOException {
        ByteBuffer buffer = ByteBuffer.wrap(data, offset, length);
        while (buffer.hasRemaining()) {
            if (this.closed) {
                throw new IOException("connection closed");
            }
            Object[] state = newState();
            Object callback;
            try {
                callback = newCallback(state);
            } catch (Throwable t) {
                throw new IOException("callback create failed: " + t);
            }
            try {
                this.endpointWrite.invoke(this.endPoint, new Object[]{callback, new ByteBuffer[]{buffer}});
            } catch (InvocationTargetException e) {
                throw new IOException("write failed: " + e.getCause());
            } catch (Throwable t) {
                throw new IOException("write failed: " + t);
            }
            while (!isDone(state) && !this.closed) {
                await(state, READ_POLL_TIMEOUT);
            }
            if (getFailure(state) != null) {
                throw new IOException("write failed: " + getFailure(state));
            }
            if (!isDone(state)) {
                throw new IOException("connection closed");
            }
        }
    }

    private void flushWire() throws IOException {
        if (this.wireMode == MODE_SOCKET) {
            this.output.flush();
        }
    }

    private void closeConnection() {
        if (this.closed) {
            return;
        }
        this.closed = true;
        if (this.wireMode == MODE_SOCKET) {
            closeQuietly(this.output);
            closeQuietly(this.input);
            closeQuietly(this.socket);
        } else if (this.endpointClose != null) {
            try {
                this.endpointClose.invoke(this.endPoint, new Object[0]);
            } catch (Throwable ignored) {
            }
        }
        suppressContainerResponse();
        this.socket = null;
        this.input = null;
        this.output = null;
        this.endPoint = null;
    }

    private void suppressContainerResponse() {
        if (this.coreRequest != null) {
            invoke(this.coreRequest, "setHandled", new Class[]{Boolean.TYPE}, new Object[]{Boolean.TRUE});
        }
        IOException failure = new IOException("websocket connection taken over");
        if (this.httpChannel != null && !isJetty12EeChannel(this.httpChannel)) {
            Method abort = findMethod(this.httpChannel, "abort", new Class[]{Throwable.class});
            if (abort != null) {
                try {
                    abort.invoke(this.httpChannel, new Object[]{failure});
                    return;
                } catch (Throwable ignored) {
                }
            }
            abort = findMethod(this.httpChannel, "abort", new Class[0]);
            if (abort != null) {
                try {
                    abort.invoke(this.httpChannel, new Object[0]);
                    return;
                } catch (Throwable ignored) {
                }
            }
        }
        if (this.coreRequest != null) {
            Method fail = findMethod(this.coreRequest, "fail", new Class[]{Throwable.class});
            if (fail != null) {
                try {
                    fail.invoke(this.coreRequest, new Object[]{failure});
                    return;
                } catch (Throwable ignored) {
                }
            }
            invoke(this.coreRequest, "setHandled", new Class[]{Boolean.TYPE}, new Object[]{Boolean.TRUE});
        }
    }

    private static boolean isJetty12EeChannel(Object channel) {
        return channel.getClass().getName().startsWith("org.eclipse.jetty.ee");
    }

    private void writeHandshake(String accept) throws IOException {
        String response = "HTTP/1.1 101 Switching Protocols\r\n"
                + "Upgrade: websocket\r\n"
                + "Connection: Upgrade\r\n"
                + "X-Accel-Buffering: no\r\n"
                + "Sec-WebSocket-Accept: " + accept + "\r\n\r\n";
        byte[] data = response.getBytes(UTF8);
        synchronized (this.writeLock) {
            writeWire(data, 0, data.length);
            flushWire();
        }
    }

    private void frameLoop() {
        ByteArrayOutputStream fragments = null;
        int fragmentOpcode = -1;
        try {
            int b1;
            while (!this.closed && (b1 = readWireByte()) != -1) {
                boolean fin = (b1 & 0x80) != 0;
                int opcode = b1 & 0x0F;
                if ((b1 & 0x70) != 0) {
                    closeWith(1002, "unexpected reserved bits");
                    return;
                }
                int b2 = readWireByte();
                if (b2 == -1) {
                    break;
                }
                boolean masked = (b2 & 0x80) != 0;
                long length = b2 & 0x7F;
                if (length == 126L) {
                    int b3 = readWireByte();
                    int b4 = readWireByte();
                    if ((b3 | b4) < 0) {
                        return;
                    }
                    length = ((long) b3 << 8) | (long) b4;
                } else if (length == 127L) {
                    length = 0L;
                    for (int i = 0; i < 8; i++) {
                        int b = readWireByte();
                        if (b < 0) {
                            return;
                        }
                        length = (length << 8) | (long) b;
                    }
                }
                if (length < 0L || length > MAX_MESSAGE_SIZE) {
                    closeWith(1009, "message too big");
                    return;
                }
                if (!masked) {
                    closeWith(1002, "client frame must be masked");
                    return;
                }
                if (opcode >= 8 && (!fin || length > 125L)) {
                    closeWith(1002, "invalid control frame");
                    return;
                }
                byte[] mask = new byte[4];
                readFully(mask, 0, mask.length);
                byte[] message = readMaskedPayload(length, mask);
                if (opcode == OP_CLOSE) {
                    if (message.length == 1) {
                        closeWith(1002, "invalid close frame");
                        return;
                    }
                    sendFrame(OP_CLOSE, message);
                    closeConnection();
                    return;
                }
                if (opcode == OP_PING) {
                    sendFrame(OP_PONG, message);
                    continue;
                }
                if (opcode == OP_PONG) {
                    continue;
                }
                if (opcode == OP_CONT) {
                    if (fragments == null) {
                        closeWith(1002, "unexpected continuation");
                        return;
                    }
                    fragments.write(message);
                    if (fragments.size() > MAX_MESSAGE_SIZE) {
                        closeWith(1009, "message too big");
                        return;
                    }
                    if (fin) {
                        dispatch(fragmentOpcode, fragments.toByteArray());
                        fragments = null;
                        fragmentOpcode = -1;
                    }
                    continue;
                }
                if (opcode == OP_TEXT || opcode == OP_BINARY) {
                    if (fragments != null) {
                        closeWith(1002, "expected continuation");
                        return;
                    }
                    if (fin) {
                        dispatch(opcode, message);
                    } else {
                        fragmentOpcode = opcode;
                        fragments = new ByteArrayOutputStream();
                        fragments.write(message);
                    }
                    continue;
                }
                closeWith(1002, "unknown opcode");
                return;
            }
        } catch (Throwable ignored) {
        }
    }

    private void dispatch(int opcode, byte[] message) {
        if (opcode == OP_TEXT) {
            invokeQuietly(this.onReadText, this.shell, new Object[]{this, new String(message, UTF8)});
        } else {
            invokeQuietly(this.onReadBinary, this.shell, new Object[]{this, message});
        }
    }

    public void sendText(String text) {
        sendFrame(OP_TEXT, text.getBytes(UTF8));
    }

    public void sendBinary(byte[] data) {
        sendFrame(OP_BINARY, data);
    }

    public void close() {
        closeWith(1000, null);
    }

    private void sendFrame(int opcode, byte[] data) {
        synchronized (this.writeLock) {
            if (this.closed) {
                return;
            }
            try {
                byte[] header;
                int length = data.length;
                if (length <= 125) {
                    header = new byte[]{0, (byte) length};
                } else if (length <= 65535) {
                    header = new byte[]{0, 126, (byte) ((length >>> 8) & 0xFF), (byte) (length & 0xFF)};
                } else {
                    header = new byte[10];
                    header[1] = 127;
                    for (int i = 0; i < 8; i++) {
                        header[9 - i] = (byte) (((long) length >>> (8 * i)) & 0xFFL);
                    }
                }
                header[0] = (byte) (0x80 | opcode);
                writeWire(header, 0, header.length);
                writeWire(data, 0, data.length);
                flushWire();
            } catch (Throwable t) {
                closeConnection();
            }
        }
    }

    private void closeWith(int code, String reason) {
        byte[] reasonBytes = reason == null ? new byte[0] : reason.getBytes(UTF8);
        byte[] data = new byte[2 + reasonBytes.length];
        data[0] = (byte) ((code >>> 8) & 0xFF);
        data[1] = (byte) (code & 0xFF);
        System.arraycopy(reasonBytes, 0, data, 2, reasonBytes.length);
        sendFrame(OP_CLOSE, data);
        closeConnection();
    }

    public Object getAttribute(String name) {
        Map map = this.attributes;
        return map == null ? null : map.get(name);
    }

    public void setAttribute(String name, Object value) {
        if (this.attributes == null) {
            this.attributes = new HashMap();
        }
        if (value == null) {
            this.attributes.remove(name);
        } else {
            this.attributes.put(name, value);
        }
    }

    public void startPump(InputStream targetInput) {
        if (targetInput == null) {
            return;
        }
        this.pumpInput = targetInput;
        Thread thread = new Thread(this, "rawws-pump");
        thread.setDaemon(true);
        thread.setContextClassLoader(getClass().getClassLoader());
        thread.start();
    }

    @Override
    public void run() {
        InputStream targetInput = this.pumpInput;
        if (targetInput == null) {
            return;
        }
        byte[] buffer = new byte[IO_BUFFER_SIZE];
        try {
            int count;
            while (!this.closed && (count = targetInput.read(buffer)) != -1) {
                if (count <= 0) {
                    continue;
                }
                byte[] data = new byte[count];
                System.arraycopy(buffer, 0, data, 0, count);
                sendBinary(data);
            }
        } catch (Throwable ignored) {
        }
        closeWith(1000, null);
    }

    private Object newCallback(Object[] state) {
        Object callback = Proxy.newProxyInstance(
                this.callbackClass.getClassLoader(),
                new Class[]{this.callbackClass},
                this);
        synchronized (this.callbacks) {
            this.callbacks.put(callback, state);
        }
        return callback;
    }

    private static Object[] newState() {
        return new Object[]{Boolean.FALSE, null};
    }

    @Override
    public Object invoke(Object proxy, Method method, Object[] args) {
        String name = method.getName();
        if ("hashCode".equals(name)) {
            return Integer.valueOf(System.identityHashCode(proxy));
        }
        if ("equals".equals(name)) {
            return Boolean.valueOf(proxy == (args != null && args.length > 0 ? args[0] : null));
        }
        if ("toString".equals(name)) {
            return "RawWsHelperCallback";
        }
        if ("isNonBlocking".equals(name)) {
            return Boolean.FALSE;
        }
        if ("getInvocationType".equals(name)) {
            return this.callbackInvocationType;
        }
        if (!"succeeded".equals(name) && !"failed".equals(name) && !"completed".equals(name)) {
            return null;
        }
        Object[] state;
        synchronized (this.callbacks) {
            state = (Object[]) this.callbacks.remove(proxy);
        }
        if (state == null) {
            return null;
        }
        if ("failed".equals(name)) {
            Throwable err = args != null && args.length > 0 && args[0] instanceof Throwable
                    ? (Throwable) args[0]
                    : new IOException("websocket callback failed");
            finish(state, err);
        } else {
            finish(state, null);
        }
        return null;
    }

    private static void finish(Object[] state, Throwable throwable) {
        synchronized (state) {
            if (!Boolean.TRUE.equals(state[0])) {
                state[0] = Boolean.TRUE;
                state[1] = throwable;
                state.notifyAll();
            }
        }
    }

    private static boolean isDone(Object[] state) {
        synchronized (state) {
            return Boolean.TRUE.equals(state[0]);
        }
    }

    private static Throwable getFailure(Object[] state) {
        synchronized (state) {
            return (Throwable) state[1];
        }
    }

    private static void await(Object[] state, long millis) throws IOException {
        synchronized (state) {
            if (Boolean.TRUE.equals(state[0])) {
                return;
            }
            try {
                state.wait(millis);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                throw new IOException("interrupted");
            }
        }
    }

    private static boolean isEndPoint(Object target) {
        Class clazz = target.getClass();
        if (clazz.getName().indexOf("EndPoint") < 0 && !hasEndPointInterface(clazz)) {
            return false;
        }
        boolean fill = false;
        boolean flush = false;
        boolean close = false;
        Method[] methods = clazz.getMethods();
        for (int i = 0; i < methods.length; i++) {
            Method method = methods[i];
            if ("fill".equals(method.getName()) && method.getParameterTypes().length == 1) {
                fill = true;
            } else if ("flush".equals(method.getName()) && method.getParameterTypes().length == 1) {
                flush = true;
            } else if ("close".equals(method.getName()) && method.getParameterTypes().length == 0) {
                close = true;
            }
        }
        return fill && flush && close;
    }

    private static boolean hasEndPointInterface(Class clazz) {
        while (clazz != null && clazz != Object.class) {
            Class[] interfaces = clazz.getInterfaces();
            for (int i = 0; i < interfaces.length; i++) {
                if ("EndPoint".equals(interfaces[i].getSimpleName())) {
                    return true;
                }
            }
            clazz = clazz.getSuperclass();
        }
        return false;
    }

    private static Method findNamedMethod(Object target, String name, int parameterCount) {
        Method[] methods = target.getClass().getMethods();
        for (int i = 0; i < methods.length; i++) {
            Method method = methods[i];
            if (name.equals(method.getName()) && method.getParameterTypes().length == parameterCount) {
                return method;
            }
        }
        return null;
    }

    private static boolean hasMethod(Object target, String name, Class[] parameterTypes) {
        return findMethod(target, name, parameterTypes) != null;
    }

    private static int invokeInt(Method method, Object target, Object[] args) throws IOException {
        try {
            Object result = method.invoke(target, args);
            return result instanceof Integer ? ((Integer) result).intValue() : 0;
        } catch (InvocationTargetException e) {
            Throwable cause = e.getCause();
            if (cause instanceof IOException) {
                throw (IOException) cause;
            }
            throw new IOException("endpoint io failed: " + cause);
        } catch (Throwable t) {
            throw new IOException("endpoint io failed: " + t);
        }
    }

    private static int invokeIntQuietly(Method method, Object target) {
        try {
            Object result = method.invoke(target, new Object[0]);
            return result instanceof Integer ? ((Integer) result).intValue() : 0;
        } catch (Throwable ignored) {
            return 0;
        }
    }

    private static void sleepQuietly() throws IOException {
        try {
            Thread.sleep(1L);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new IOException("interrupted");
        }
    }

    private static void closeQuietly(Object closeable) {
        if (closeable == null) {
            return;
        }
        try {
            if (closeable instanceof Socket) {
                ((Socket) closeable).close();
            } else if (closeable instanceof InputStream) {
                ((InputStream) closeable).close();
            } else if (closeable instanceof OutputStream) {
                ((OutputStream) closeable).close();
            }
        } catch (Throwable ignored) {
        }
    }

    private static Object getField(Object target, String name) {
        if (target == null) {
            return null;
        }
        for (Class clazz = target.getClass(); clazz != null && clazz != Object.class; clazz = clazz.getSuperclass()) {
            try {
                Field field = clazz.getDeclaredField(name);
                field.setAccessible(true);
                return field.get(target);
            } catch (NoSuchFieldException ignored) {
            } catch (Throwable ignored) {
                return null;
            }
        }
        return null;
    }

    private static Object invoke(Object target, String name, Class[] parameterTypes, Object[] args) {
        if (target == null) {
            return null;
        }
        try {
            Method method = target.getClass().getMethod(name, parameterTypes);
            return method.invoke(target, args);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Method findMethod(Object target, String name, Class[] parameterTypes) {
        if (target == null) {
            return null;
        }
        try {
            return target.getClass().getMethod(name, parameterTypes);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static void invokeQuietly(Method method, Object target, Object[] args) {
        if (method == null) {
            return;
        }
        try {
            method.invoke(target, args);
        } catch (Throwable ignored) {
        }
    }

    private static String acceptKey(String key) {
        try {
            MessageDigest sha1 = MessageDigest.getInstance("SHA-1");
            return base64Encode(sha1.digest((key + GUID).getBytes(UTF8)));
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static String base64Encode(byte[] data) {
        try {
            Class base64Class = Class.forName("java.util.Base64");
            Object encoder = base64Class.getMethod("getEncoder", new Class[0]).invoke(null, new Object[0]);
            return (String) encoder.getClass().getMethod("encodeToString", new Class[]{byte[].class})
                    .invoke(encoder, new Object[]{data});
        } catch (Throwable ignored) {
        }
        try {
            Class encoderClass = Class.forName("sun.misc.BASE64Encoder");
            Object encoder = encoderClass.newInstance();
            String value = (String) encoderClass.getMethod("encode", new Class[]{byte[].class})
                    .invoke(encoder, new Object[]{data});
            return value.replace("\n", "").replace("\r", "");
        } catch (Throwable ignored) {
            return null;
        }
    }
}
