public final class FaultThrowPlugin {
    public boolean equals(Object obj) {
        if (obj instanceof Object[]) {
            Object[] ctx = (Object[]) obj;
            if (ctx.length > 0 && "exec".equals(ctx[0])) {
                throw new RuntimeException("simulated plugin crash");
            }
            return true;
        }
        return false;
    }
}
