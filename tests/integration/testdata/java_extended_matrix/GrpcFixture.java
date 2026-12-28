import io.grpc.CallOptions;
import io.grpc.Channel;
import io.grpc.ClientInterceptors;
import io.grpc.ManagedChannel;
import io.grpc.Metadata;
import io.grpc.MethodDescriptor;
import io.grpc.Server;
import io.grpc.ServerCall;
import io.grpc.ServerCallHandler;
import io.grpc.ServerServiceDefinition;
import io.grpc.Status;
import io.grpc.netty.NettyChannelBuilder;
import io.grpc.netty.NettyServerBuilder;
import io.grpc.stub.ClientCalls;
import io.grpc.stub.MetadataUtils;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.Map;

public final class GrpcFixture {
    private static ManagedChannel channel;
    private static final MethodDescriptor<byte[], byte[]> METHOD = MethodDescriptor.<byte[], byte[]>newBuilder()
            .setType(MethodDescriptor.MethodType.UNARY)
            .setFullMethodName("noone.Echo/Call")
            .setRequestMarshaller(new BytesMarshaller())
            .setResponseMarshaller(new BytesMarshaller())
            .build();

    public static void main(String[] args) throws Exception {
        ServerCallHandler<byte[], byte[]> handler = new ServerCallHandler<byte[], byte[]>() {
            @Override
            public ServerCall.Listener<byte[]> startCall(ServerCall<byte[], byte[]> call, Metadata headers) {
                call.request(1);
                return new ServerCall.Listener<byte[]>() {
                    private byte[] request;

                    @Override
                    public void onMessage(byte[] message) {
                        request = message;
                    }

                    @Override
                    public void onHalfClose() {
                        byte[] prefix = "echo:".getBytes(StandardCharsets.UTF_8);
                        byte[] value = request == null ? new byte[0] : request;
                        byte[] response = new byte[prefix.length + value.length];
                        System.arraycopy(prefix, 0, response, 0, prefix.length);
                        System.arraycopy(value, 0, response, prefix.length, value.length);
                        call.sendHeaders(new Metadata());
                        call.sendMessage(response);
                        call.close(Status.OK, new Metadata());
                    }
                };
            }
        };
        ServerServiceDefinition definition = ServerServiceDefinition.builder("noone.Echo")
                .addMethod(METHOD, handler)
                .build();
        final Server server = NettyServerBuilder.forPort(0).addService(definition).build().start();
        channel = NettyChannelBuilder.forAddress("127.0.0.1", server.getPort()).usePlaintext().build();
        MatrixHttp.start(new MatrixHttp.Handler() {
            @Override
            public byte[] handle(String path, Map<String, String> headers, byte[] body) throws Exception {
                if ("/business".equals(path)) {
                    return "{\"business_ok\":true}".getBytes(StandardCharsets.UTF_8);
                }
                if ("/verify".equals(path)) {
                    byte[] reply = call(new Metadata(), "verify".getBytes(StandardCharsets.UTF_8));
                    if (!"echo:verify".equals(new String(reply, StandardCharsets.UTF_8))) {
                        throw new IllegalStateException("gRPC business call failed: "
                                + new String(reply, StandardCharsets.UTF_8));
                    }
                    return "{\"business_ok\":true}".getBytes(StandardCharsets.UTF_8);
                }
                if ("/wire".equals(path)) {
                    return call(toMetadata(headers), body);
                }
                return null;
            }
        });
        Runtime.getRuntime().addShutdownHook(new Thread(new Runnable() {
            @Override
            public void run() {
                channel.shutdownNow();
                server.shutdownNow();
            }
        }));
    }

    private static byte[] call(Metadata headers, byte[] body) {
        Channel intercepted = ClientInterceptors.intercept(
                channel, MetadataUtils.newAttachHeadersInterceptor(headers));
        return ClientCalls.blockingUnaryCall(intercepted, METHOD, CallOptions.DEFAULT, body);
    }

    private static Metadata toMetadata(Map<String, String> headers) {
        Metadata metadata = new Metadata();
        for (Map.Entry<String, String> entry : headers.entrySet()) {
            if (entry.getKey().regionMatches(true, 0, "X-", 0, 2)) {
                metadata.put(Metadata.Key.of(entry.getKey(), Metadata.ASCII_STRING_MARSHALLER), entry.getValue());
            }
        }
        return metadata;
    }

    private static final class BytesMarshaller implements MethodDescriptor.Marshaller<byte[]> {
        @Override
        public InputStream stream(byte[] value) {
            return new ByteArrayInputStream(value);
        }

        @Override
        public byte[] parse(InputStream input) {
            try {
                ByteArrayOutputStream out = new ByteArrayOutputStream();
                byte[] buffer = new byte[4096];
                int count;
                while ((count = input.read(buffer)) >= 0) {
                    out.write(buffer, 0, count);
                }
                return out.toByteArray();
            } catch (IOException error) {
                throw new IllegalStateException(error);
            }
        }
    }
}
