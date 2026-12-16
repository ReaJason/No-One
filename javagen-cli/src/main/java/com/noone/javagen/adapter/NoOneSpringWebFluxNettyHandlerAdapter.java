package com.noone.javagen.adapter;

import io.netty.buffer.ByteBuf;
import io.netty.channel.ChannelHandlerContext;
import io.netty.channel.ChannelInboundHandler;
import io.netty.handler.codec.http.FullHttpRequest;
import io.netty.handler.codec.http.HttpContent;
import io.netty.handler.codec.http.HttpRequest;
import io.netty.handler.codec.http.LastHttpContent;
import io.netty.util.ReferenceCountUtil;

public class NoOneSpringWebFluxNettyHandlerAdapter extends NoOneNettyAdapterBase implements ChannelInboundHandler {

    private HttpRequest pendingRequest;
    private java.io.ByteArrayOutputStream pendingBody;
    private boolean streamingHttp;

    public NoOneSpringWebFluxNettyHandlerAdapter() {
        super();
    }

    @Override
    public void channelRegistered(ChannelHandlerContext ctx) throws Exception { ctx.fireChannelRegistered(); }

    @Override
    public void channelUnregistered(ChannelHandlerContext ctx) throws Exception { ctx.fireChannelUnregistered(); }

    @Override
    public void channelActive(ChannelHandlerContext ctx) throws Exception { ctx.fireChannelActive(); }

    @Override
    public void channelInactive(ChannelHandlerContext ctx) throws Exception {
        streamingHttp = false;
        releasePendingRequest();
        callStreamBridge(new Object[]{"handle_inactive", ctx});
        ctx.fireChannelInactive();
    }

    @Override
    public void channelRead(ChannelHandlerContext ctx, Object msg) throws Exception {
        if (msg instanceof FullHttpRequest) {
            FullHttpRequest request = (FullHttpRequest) msg;
            if (!matchesNettyRequest(request)) {
                ctx.fireChannelRead(msg);
                return;
            }
            if (request.content().readableBytes() > cfgMaxEncodedBodyBytes()) {
                writeNettyResponse(ctx, request, 400, null);
                ReferenceCountUtil.release(msg);
                return;
            }
            byte[] body = new byte[request.content().readableBytes()];
            request.content().getBytes(request.content().readerIndex(), body);
            try {
                handleNnepNetty(ctx, request, body);
            } finally {
                ReferenceCountUtil.release(msg);
            }
            return;
        }
        if (msg instanceof HttpRequest) {
            HttpRequest request = (HttpRequest) msg;
            if (!matchesNettyRequest(request)) {
                ctx.fireChannelRead(msg);
                return;
            }
            if (callStreamBridge(new Object[]{"is_stream_start", request})
                    && callStreamBridge(new Object[]{"handle_http_start", ctx, request})) {
                streamingHttp = true;
                return;
            }
            pendingRequest = request;
            pendingBody = new java.io.ByteArrayOutputStream();
            return;
        }
        if (msg instanceof HttpContent && streamingHttp) {
            boolean last = msg instanceof LastHttpContent;
            if (last) streamingHttp = false;
            if (!callStreamBridge(new Object[]{"handle_frame", ctx, msg})) ReferenceCountUtil.release(msg);
            return;
        }
        if (msg instanceof HttpContent && pendingRequest != null) {
            HttpContent content = (HttpContent) msg;
            ByteBuf buffer = content.content();
            byte[] bytes = new byte[buffer.readableBytes()];
            buffer.getBytes(buffer.readerIndex(), bytes);
            if (pendingBody.size() + bytes.length > cfgMaxEncodedBodyBytes()) {
                ReferenceCountUtil.release(msg);
                HttpRequest request = pendingRequest;
                pendingRequest = null;
                pendingBody = null;
                writeNettyResponse(ctx, request, 400, null);
                ReferenceCountUtil.release(request);
                return;
            }
            pendingBody.write(bytes);
            boolean last = msg instanceof LastHttpContent;
            ReferenceCountUtil.release(msg);
            if (last) {
                HttpRequest request = pendingRequest;
                byte[] body = pendingBody.toByteArray();
                pendingRequest = null;
                pendingBody = null;
                handleNnepNetty(ctx, request, body);
                ReferenceCountUtil.release(request);
            }
            return;
        }
        if (callStreamBridge(new Object[]{"handle_frame", ctx, msg})) return;
        ctx.fireChannelRead(msg);
    }

    @Override
    public void channelReadComplete(ChannelHandlerContext ctx) throws Exception {
        if (pendingRequest != null || streamingHttp) {
            if (!ctx.channel().config().isAutoRead()) ctx.read();
            return;
        }
        ctx.fireChannelReadComplete();
    }

    @Override
    public void userEventTriggered(ChannelHandlerContext ctx, Object evt) throws Exception { ctx.fireUserEventTriggered(evt); }

    @Override
    public void channelWritabilityChanged(ChannelHandlerContext ctx) throws Exception { ctx.fireChannelWritabilityChanged(); }

    @Override
    public void exceptionCaught(ChannelHandlerContext ctx, Throwable cause) throws Exception { ctx.fireExceptionCaught(cause); }

    @Override
    public void handlerAdded(ChannelHandlerContext ctx) throws Exception { }

    @Override
    public void handlerRemoved(ChannelHandlerContext ctx) throws Exception {
        streamingHttp = false;
        releasePendingRequest();
    }

    private void releasePendingRequest() {
        HttpRequest request = pendingRequest;
        pendingRequest = null;
        pendingBody = null;
        if (request != null) ReferenceCountUtil.release(request);
    }
}
