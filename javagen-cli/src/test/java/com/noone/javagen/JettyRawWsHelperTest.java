package com.noone.javagen;

import org.junit.jupiter.api.Test;
import org.objectweb.asm.ClassWriter;
import org.objectweb.asm.MethodVisitor;
import org.objectweb.asm.Opcodes;

import java.io.ByteArrayOutputStream;
import java.io.EOFException;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.ByteBuffer;
import java.nio.channels.ByteChannel;
import java.nio.channels.Channels;
import java.nio.channels.Pipe;
import java.nio.charset.StandardCharsets;
import java.util.Arrays;
import java.util.concurrent.BlockingQueue;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

public class JettyRawWsHelperTest {

    public static class NativeBufferImpl {
        private final byte[] data;
        private int getIndex;
        private int putIndex;

        public NativeBufferImpl(int capacity) {
            this.data = new byte[capacity];
        }

        public int length() {
            return putIndex - getIndex;
        }

        public void clear() {
            getIndex = 0;
            putIndex = 0;
        }

        public int put(byte[] src, int offset, int length) {
            if (length < 0 || putIndex + length > data.length) {
                throw new IndexOutOfBoundsException("put overflow: put=" + putIndex + " len=" + length);
            }
            System.arraycopy(src, offset, data, putIndex, length);
            putIndex += length;
            return length;
        }

        public int get(byte[] dst, int offset, int length) {
            if (length < 0 || getIndex + length > putIndex) {
                throw new IndexOutOfBoundsException("get underflow: get=" + getIndex + " put=" + putIndex + " len=" + length);
            }
            System.arraycopy(data, getIndex, dst, offset, length);
            getIndex += length;
            return length;
        }

        int readFrom(Pipe.SourceChannel src) throws IOException {
            int space = data.length - putIndex;
            if (space <= 0) {
                return 0;
            }
            ByteBuffer view = ByteBuffer.wrap(data, putIndex, space);
            int n = src.read(view);
            if (n > 0) {
                putIndex += n;
            }
            return n;
        }

        int writeTo(Pipe.SinkChannel dst) throws IOException {
            int len = length();
            if (len <= 0) {
                return 0;
            }
            ByteBuffer view = ByteBuffer.wrap(data, getIndex, len);
            int n = dst.write(view);
            if (n > 0) {
                getIndex += n;
            }
            return n;
        }
    }

    private static final class DuplexByteChannel implements ByteChannel {
        private final Pipe.SourceChannel in;
        private final Pipe.SinkChannel out;

        DuplexByteChannel(Pipe.SourceChannel in, Pipe.SinkChannel out) {
            this.in = in;
            this.out = out;
        }

        @Override
        public int read(ByteBuffer dst) throws IOException {
            return in.read(dst);
        }

        @Override
        public int write(ByteBuffer src) throws IOException {
            return out.write(src);
        }

        @Override
        public boolean isOpen() {
            return in.isOpen() && out.isOpen();
        }

        @Override
        public void close() throws IOException {
            try {
                in.close();
            } finally {
                out.close();
            }
        }
    }

    public static class NativeEndPoint {
        private final Pipe.SourceChannel serverRead;
        private final Pipe.SinkChannel serverWrite;
        private final DuplexByteChannel transport;

        public NativeEndPoint(Pipe.SourceChannel serverRead, Pipe.SinkChannel serverWrite) {
            this.serverRead = serverRead;
            this.serverWrite = serverWrite;
            this.transport = new DuplexByteChannel(serverRead, serverWrite);
        }

        public Object getTransport() {
            return transport;
        }

        public void setMaxIdleTime(int millis) {
        }

        public int fill(NativeBufferImpl buf) throws IOException {
            return buf.readFrom(serverRead);
        }

        public int flush(NativeBufferImpl buf) throws IOException {
            return buf.writeTo(serverWrite);
        }

        public void close() throws IOException {
            transport.close();
        }
    }

    public static final class FakeRequest {
        @SuppressWarnings("unused")
        private final Object _endp;

        FakeRequest(Object endp) {
            this._endp = endp;
        }

        public String getMethod() {
            return "GET";
        }

        public String getHeader(String name) {
            if ("Sec-WebSocket-Key".equalsIgnoreCase(name)) {
                return "dGhlIHNhbXBsZSBub25jZQ==";
            }
            return null;
        }
    }

    public static final class EchoShell {
        final BlockingQueue<byte[]> serverOutbound = new LinkedBlockingQueue<>();
        final CountDownLatch started = new CountDownLatch(1);
        final CountDownLatch disconnected = new CountDownLatch(1);
        final AtomicReference<Object> helperRef = new AtomicReference<>();

        public void onStart(Object helper) {
            helperRef.set(helper);
            started.countDown();
        }

        public void onReadBinary(Object helper, byte[] payload) {
            serverOutbound.add(payload);
        }

        public void onReadText(Object helper, String text) {
        }

        public void onDisconnect(Object helper) {
            disconnected.countDown();
        }
    }

    private static byte[] defineSubclassBytes(String internalName, String superInternalName) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(Opcodes.V1_8, Opcodes.ACC_PUBLIC, internalName, null, superInternalName, null);
        MethodVisitor mv = cw.visitMethod(Opcodes.ACC_PUBLIC, "<init>", "(I)V", null, null);
        mv.visitCode();
        mv.visitVarInsn(Opcodes.ALOAD, 0);
        mv.visitVarInsn(Opcodes.ILOAD, 1);
        mv.visitMethodInsn(Opcodes.INVOKESPECIAL, superInternalName, "<init>", "(I)V", false);
        mv.visitInsn(Opcodes.RETURN);
        mv.visitMaxs(2, 2);
        mv.visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static final class Jetty7Loader extends ClassLoader {
        private final byte[] bufferBytes;
        private final byte[] endpointBytes;

        Jetty7Loader(ClassLoader parent, byte[] bufferBytes, byte[] endpointBytes) {
            super(parent);
            this.bufferBytes = bufferBytes;
            this.endpointBytes = endpointBytes;
        }

        @Override
        protected Class<?> findClass(String name) throws ClassNotFoundException {
            if ("org.eclipse.jetty.io.nio.IndirectNIOBuffer".equals(name)) {
                return defineClass(name, bufferBytes, 0, bufferBytes.length);
            }
            if ("org.eclipse.jetty.io.nio.TestSelectChannelEndPoint".equals(name)) {
                return defineClass(name, endpointBytes, 0, endpointBytes.length);
            }
            return super.findClass(name);
        }
    }

    private static byte[] defineEndPointSubclassBytes() {
        String superName = NativeEndPoint.class.getName().replace('.', '/');
        String subName = "org/eclipse/jetty/io/nio/TestSelectChannelEndPoint";
        ClassWriter cw = new ClassWriter(0);
        cw.visit(Opcodes.V1_8, Opcodes.ACC_PUBLIC, subName, null, superName, null);
        MethodVisitor mv = cw.visitMethod(
                Opcodes.ACC_PUBLIC,
                "<init>",
                "(Ljava/nio/channels/Pipe$SourceChannel;Ljava/nio/channels/Pipe$SinkChannel;)V",
                null,
                null);
        mv.visitCode();
        mv.visitVarInsn(Opcodes.ALOAD, 0);
        mv.visitVarInsn(Opcodes.ALOAD, 1);
        mv.visitVarInsn(Opcodes.ALOAD, 2);
        mv.visitMethodInsn(
                Opcodes.INVOKESPECIAL,
                superName,
                "<init>",
                "(Ljava/nio/channels/Pipe$SourceChannel;Ljava/nio/channels/Pipe$SinkChannel;)V",
                false);
        mv.visitInsn(Opcodes.RETURN);
        mv.visitMaxs(3, 3);
        mv.visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    @Test
    void nativeBufferModeHandlesConcurrentFullDuplexWithoutCorruption() throws Exception {
        byte[] bufferSubclass = defineSubclassBytes(
                "org/eclipse/jetty/io/nio/IndirectNIOBuffer",
                NativeBufferImpl.class.getName().replace('.', '/'));
        byte[] endpointSubclass = defineEndPointSubclassBytes();
        Jetty7Loader loader = new Jetty7Loader(getClass().getClassLoader(), bufferSubclass, endpointSubclass);
        Class<?> endpointClass = loader.loadClass("org.eclipse.jetty.io.nio.TestSelectChannelEndPoint");

        Pipe clientToServer = Pipe.open();
        Pipe serverToClient = Pipe.open();
        Object endPoint = endpointClass
                .getConstructor(Pipe.SourceChannel.class, Pipe.SinkChannel.class)
                .newInstance(clientToServer.source(), serverToClient.sink());

        FakeRequest request = new FakeRequest(endPoint);
        EchoShell shell = new EchoShell();
        JettyRawWsHelper helper = new JettyRawWsHelper();
        AtomicReference<Throwable> serverFailure = new AtomicReference<>();

        Thread serverThread = new Thread(() -> {
            try {
                boolean hijacked = helper.equals(new Object[]{request, new Object(), shell});
                if (!hijacked) {
                    serverFailure.set(new AssertionError("JettyRawWsHelper failed to hijack native NIO endpoint"));
                }
            } catch (Throwable t) {
                serverFailure.set(t);
            }
        }, "jetty-rawws-server");
        serverThread.start();

        InputStream clientIn = Channels.newInputStream(serverToClient.source());
        OutputStream clientOut = Channels.newOutputStream(clientToServer.sink());

        String handshake = readHttpHeaders(clientIn);
        assertTrue(handshake.startsWith("HTTP/1.1 101 Switching Protocols\r\n"), handshake);
        assertTrue(shell.started.await(5, TimeUnit.SECONDS), "onStart not invoked");

        final int totalFrames = 400;
        AtomicReference<Throwable> senderFailure = new AtomicReference<>();
        Thread muxSenderThread = new Thread(() -> {
            try {
                for (int i = 0; i < totalFrames; i++) {
                    byte[] payload = shell.serverOutbound.poll(10, TimeUnit.SECONDS);
                    if (payload == null) {
                        throw new AssertionError("timed out waiting for inbound frame #" + i);
                    }
                    helper.sendBinary(payload);
                }
            } catch (Throwable t) {
                senderFailure.set(t);
            }
        }, "jetty-rawws-mux-sender");
        muxSenderThread.start();

        byte[][] expected = new byte[totalFrames][];
        for (int i = 0; i < totalFrames; i++) {
            int size = (i % 10 == 0) ? 12288 : 128 + (i % 512);
            byte[] payload = new byte[size];
            for (int j = 0; j < size; j++) {
                payload[j] = (byte) ((i * 31 + j) & 0xFF);
            }
            expected[i] = payload;
        }

        AtomicReference<Throwable> clientWriterFailure = new AtomicReference<>();
        Thread clientWriter = new Thread(() -> {
            try {
                for (int i = 0; i < totalFrames; i++) {
                    writeMaskedBinaryFrame(clientOut, expected[i], i);
                }
                clientOut.flush();
            } catch (Throwable t) {
                clientWriterFailure.set(t);
            }
        }, "jetty-rawws-client-writer");
        clientWriter.start();

        for (int i = 0; i < totalFrames; i++) {
            byte[] echoed = readUnmaskedBinaryFrame(clientIn);
            assertArrayEquals(expected[i], echoed, "corrupted frame #" + i);
        }

        writeMaskedCloseFrame(clientOut);
        clientOut.flush();
        clientWriter.join(10_000);
        muxSenderThread.join(10_000);
        serverThread.join(10_000);

        assertNull(clientWriterFailure.get(), "client writer failed: " + clientWriterFailure.get());
        assertNull(senderFailure.get(), "mux sender failed: " + senderFailure.get());
        assertNull(serverFailure.get(), "server thread failed: " + serverFailure.get());
        assertTrue(shell.disconnected.await(5, TimeUnit.SECONDS), "onDisconnect not invoked");
        assertEquals(0, shell.serverOutbound.size());
    }

    private static String readHttpHeaders(InputStream in) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        int b;
        while ((b = in.read()) != -1) {
            out.write(b);
            byte[] arr = out.toByteArray();
            int n = arr.length;
            if (n >= 4 && arr[n - 4] == '\r' && arr[n - 3] == '\n' && arr[n - 2] == '\r' && arr[n - 1] == '\n') {
                return new String(arr, StandardCharsets.UTF_8);
            }
        }
        throw new EOFException("EOF before end of handshake headers");
    }

    private static void writeMaskedBinaryFrame(OutputStream out, byte[] payload, int seed) throws IOException {
        writeMaskedFrame(out, 0x2, payload, new byte[]{
                (byte) (seed + 1), (byte) (seed + 3), (byte) (seed + 7), (byte) (seed + 11)
        });
    }

    private static void writeMaskedCloseFrame(OutputStream out) throws IOException {
        writeMaskedFrame(out, 0x8, new byte[]{0x03, (byte) 0xE8}, new byte[]{0x11, 0x22, 0x33, 0x44});
    }

    private static void writeMaskedFrame(OutputStream out, int opcode, byte[] payload, byte[] mask) throws IOException {
        out.write(0x80 | opcode);
        int len = payload.length;
        if (len <= 125) {
            out.write(0x80 | len);
        } else if (len <= 65535) {
            out.write(0x80 | 126);
            out.write((len >>> 8) & 0xFF);
            out.write(len & 0xFF);
        } else {
            out.write(0x80 | 127);
            for (int i = 7; i >= 0; i--) {
                out.write((int) (((long) len >>> (i * 8)) & 0xFFL));
            }
        }
        out.write(mask);
        byte[] masked = Arrays.copyOf(payload, payload.length);
        for (int i = 0; i < masked.length; i++) {
            masked[i] = (byte) (masked[i] ^ mask[i % 4]);
        }
        out.write(masked);
    }

    private static byte[] readUnmaskedBinaryFrame(InputStream in) throws IOException {
        int b1 = readByte(in);
        int b2 = readByte(in);
        int opcode = b1 & 0x0F;
        assertEquals(0x2, opcode, "expected binary frame opcode");
        assertEquals(0, b2 & 0x80, "server frame must be unmasked");
        long len = b2 & 0x7F;
        if (len == 126) {
            len = (readByte(in) << 8) | readByte(in);
        } else if (len == 127) {
            len = 0;
            for (int i = 0; i < 8; i++) {
                len = (len << 8) | readByte(in);
            }
        }
        byte[] data = new byte[(int) len];
        int off = 0;
        while (off < data.length) {
            int n = in.read(data, off, data.length - off);
            if (n < 0) {
                throw new EOFException("EOF mid-frame");
            }
            off += n;
        }
        return data;
    }

    private static int readByte(InputStream in) throws IOException {
        int v = in.read();
        if (v < 0) {
            throw new EOFException("unexpected EOF");
        }
        return v;
    }
}
