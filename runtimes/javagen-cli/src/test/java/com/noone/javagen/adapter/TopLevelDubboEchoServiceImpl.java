package com.noone.javagen.adapter;

public final class TopLevelDubboEchoServiceImpl implements TopLevelDubboEchoService {
    @Override
    public String echo(String msg) {
        return "pong:" + msg;
    }
}
