package com.noone.javagen.adapter;

public class AdapterTestConnector {
    public static volatile byte[] receivedSiteBaseId;
    public static volatile int receivedRuntimeFlags;
    public static volatile String frameThread;
    public static volatile Object receivedHostHook;

    public AdapterTestConnector(byte[] psk, byte[] siteBaseId, int runtimeFlags, Object hostHook) {
        if (psk == null || psk.length != 32) throw new IllegalArgumentException("PSK must be 32 bytes");
        if (siteBaseId == null || siteBaseId.length != 12) throw new IllegalArgumentException("siteBaseId must be 12 bytes");
        receivedSiteBaseId = siteBaseId.clone();
        receivedRuntimeFlags = runtimeFlags;
        receivedHostHook = hostHook;
    }

    public AdapterTestConnector(byte[] psk, byte[] siteBaseId, int runtimeFlags) {
        this(psk, siteBaseId, runtimeFlags, null);
    }

    public AdapterTestConnector(byte[] psk) {
        throw new IllegalArgumentException("SiteBaseID constructor is required");
    }

    @Override
    public boolean equals(Object value) {
        if (!(value instanceof Object[])) return super.equals(value);
        Object[] command = (Object[]) value;
        if (command.length != 4 || !"frame".equals(command[0]) || !(command[1] instanceof byte[])
                || !(command[2] instanceof byte[][])) return false;
        frameThread = Thread.currentThread().getName();
        ((byte[][]) command[2])[0] = ((byte[]) command[1]).clone();
        return true;
    }
}
