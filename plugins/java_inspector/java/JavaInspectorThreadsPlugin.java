import java.io.ByteArrayOutputStream;
import java.lang.management.ManagementFactory;
import java.lang.management.ThreadInfo;
import java.lang.management.ThreadMXBean;
import java.lang.reflect.Array;
import java.lang.reflect.Method;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Iterator;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.zip.GZIPOutputStream;

/**
 * NoOne Java Runtime Inspector threads layer plugin (java.inspector.threads)
 * for Java 5+ (bytecode 49.0).
 *
 * Actions: list, stack, deadlock, interrupt.
 * No stop/suspend/resume operations. Single top-level class: no inner or
 * anonymous classes.
 */
public final class JavaInspectorThreadsPlugin {

    private static final int MAX_JSON_CHARS = 700000;

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) return true;
        if (!"exec".equals(action)) return false;
        if (ctx.length < 3 || !(ctx[1] instanceof Map) || !(ctx[2] instanceof Map)) return false;
        runExec((Map) ctx[1], (Map) ctx[2]);
        return true;
    }

    private static void runExec(Map args, Map out) {
        String action = argStr(args, "action", "list").trim().toLowerCase(Locale.ENGLISH);
        if (action.length() == 0) action = "list";
        try {
            if ("list".equals(action)) {
                handleList(args, out);
            } else if ("stack".equals(action)) {
                handleStack(args, out);
            } else if ("deadlock".equals(action)) {
                handleDeadlock(args, out);
            } else if ("interrupt".equals(action)) {
                handleInterrupt(args, out);
            } else {
                setErr(out, "invalid_action", "unsupported threads action: " + action);
            }
        } catch (Throwable t) {
            setErr(out, "threads_error", t.getClass().getName() + ": " + safeMsg(t));
        }
    }

    private static void handleList(Map args, Map out) {
        String nameFilter = argStr(args, "name_contains", "").trim().toLowerCase(Locale.ENGLISH);
        String stateFilter = argStr(args, "state", "").trim().toUpperCase(Locale.ENGLISH);
        String daemonFilter = argStr(args, "daemon", "").trim().toLowerCase(Locale.ENGLISH);
        String groupFilter = argStr(args, "group_contains", "").trim().toLowerCase(Locale.ENGLISH);
        String sortBy = argStr(args, "sort", "id").trim().toLowerCase(Locale.ENGLISH);
        int page = clamp(argInt(args, "page", 1), 1, 10000);
        int pageSize = clamp(argInt(args, "page_size", 100), 1, 500);

        ThreadMXBean tb = null;
        boolean cpuSupported = false;
        try {
            tb = ManagementFactory.getThreadMXBean();
            cpuSupported = tb != null && tb.isThreadCpuTimeSupported() && tb.isThreadCpuTimeEnabled();
        } catch (Throwable ignored) {}

        List all = collectAllThreads();
        Map stateCounts = new HashMap();
        List rows = new ArrayList();
        for (int i = 0; i < all.size(); i++) {
            Thread t = (Thread) all.get(i);
            String state = safeState(t);
            Integer prev = (Integer) stateCounts.get(state);
            stateCounts.put(state, Integer.valueOf(prev == null ? 1 : prev.intValue() + 1));

            String name = safeName(t);
            String group = safeGroupName(t);
            boolean daemon = t.isDaemon();

            if (nameFilter.length() > 0 && name.toLowerCase(Locale.ENGLISH).indexOf(nameFilter) < 0) continue;
            if (stateFilter.length() > 0 && !"ALL".equals(stateFilter) && !stateFilter.equals(state)) continue;
            if ("1".equals(daemonFilter) || "true".equals(daemonFilter)) {
                if (!daemon) continue;
            } else if ("0".equals(daemonFilter) || "false".equals(daemonFilter)) {
                if (daemon) continue;
            }
            if (groupFilter.length() > 0 && group.toLowerCase(Locale.ENGLISH).indexOf(groupFilter) < 0) continue;

            long cpuNs = -1L;
            if (cpuSupported && tb != null) {
                try { cpuNs = tb.getThreadCpuTime(t.getId()); } catch (Throwable ignored) {}
            }
            rows.add(new Object[] { t, Long.valueOf(cpuNs), name, state, group });
        }

        sortRows(rows, sortBy);

        int filteredTotal = rows.size();
        int fromIdx = (page - 1) * pageSize;
        if (fromIdx > filteredTotal) fromIdx = filteredTotal;
        int toIdx = fromIdx + pageSize;
        if (toIdx > filteredTotal) toIdx = filteredTotal;

        boolean truncated = false;
        String truncatedReason = "";
        StringBuffer json = new StringBuffer(4096);
        json.append('{');
        json.append("\"total\":").append(all.size());
        json.append(",\"filtered_total\":").append(filteredTotal);
        json.append(",\"page\":").append(page);
        json.append(",\"page_size\":").append(pageSize);
        json.append(",\"cpu_time_supported\":").append(cpuSupported);
        json.append(",\"state_counts\":{");
        Iterator it = stateCounts.entrySet().iterator();
        boolean firstState = true;
        while (it.hasNext()) {
            Map.Entry e = (Map.Entry) it.next();
            if (!firstState) json.append(',');
            firstState = false;
            appendJsonStr(json, String.valueOf(e.getKey()));
            json.append(':').append(e.getValue());
        }
        json.append("},\"threads\":[");
        boolean firstRow = true;
        for (int i = fromIdx; i < toIdx; i++) {
            if (json.length() > MAX_JSON_CHARS) {
                truncated = true;
                truncatedReason = "output_budget";
                break;
            }
            Object[] row = (Object[]) rows.get(i);
            Thread t = (Thread) row[0];
            long cpuNs = ((Long) row[1]).longValue();
            String name = (String) row[2];
            String state = (String) row[3];
            String group = (String) row[4];
            ClassLoader tccl = safeTccl(t);
            String protReason = protectedReason(t);

            if (!firstRow) json.append(',');
            firstRow = false;
            json.append('{');
            json.append("\"id\":").append(t.getId());
            json.append(",\"name\":"); appendJsonStr(json, name);
            json.append(",\"state\":"); appendJsonStr(json, state);
            json.append(",\"daemon\":").append(t.isDaemon());
            json.append(",\"priority\":").append(t.getPriority());
            json.append(",\"alive\":").append(isThreadAlive(t));
            json.append(",\"interrupted\":").append(t.isInterrupted());
            json.append(",\"group\":"); appendJsonStr(json, group);
            json.append(",\"tccl_class\":"); appendJsonStr(json, tccl != null ? tccl.getClass().getName() : "bootstrap");
            json.append(",\"tccl_loader_id\":"); appendJsonStr(json, loaderId(tccl));
            json.append(",\"cpu_time_ns\":").append(cpuNs);
            json.append(",\"protected\":").append(protReason.length() > 0);
            json.append(",\"protected_reason\":"); appendJsonStr(json, protReason);
            json.append('}');
        }
        json.append("],\"truncated\":").append(truncated);
        json.append(",\"truncated_reason\":"); appendJsonStr(json, truncatedReason);
        json.append('}');

        writeGzipJson(out, json.toString(), truncated, truncatedReason);
    }

    private static void handleStack(Map args, Map out) {
        String idRaw = argStr(args, "thread_id", "").trim();
        String nameRaw = argStr(args, "thread_name", "").trim();
        int maxFrames = clamp(argInt(args, "max_frames", 64), 1, 256);
        boolean includeLocks = boolArg(args, "include_locks", true);

        if (idRaw.length() == 0 && nameRaw.length() == 0) {
            setErr(out, "invalid_argument", "thread_id or thread_name is required");
            return;
        }
        Thread target = null;
        List all = collectAllThreads();
        if (idRaw.length() > 0) {
            long wantId;
            try { wantId = Long.parseLong(idRaw); } catch (Throwable t) {
                setErr(out, "invalid_argument", "invalid thread_id: " + idRaw);
                return;
            }
            for (int i = 0; i < all.size(); i++) {
                Thread t = (Thread) all.get(i);
                if (t.getId() == wantId) {
                    target = t;
                    break;
                }
            }
        } else {
            List matches = new ArrayList();
            for (int i = 0; i < all.size(); i++) {
                Thread t = (Thread) all.get(i);
                if (nameRaw.equals(safeName(t))) matches.add(t);
            }
            if (matches.size() > 1) {
                setErr(out, "ambiguous_thread", "multiple threads named " + nameRaw + "; specify thread_id");
                return;
            }
            if (matches.size() == 1) target = (Thread) matches.get(0);
        }
        if (target == null) {
            setErr(out, "thread_not_found", "thread not found");
            return;
        }

        ThreadInfo info = fetchThreadInfo(target.getId(), includeLocks, maxFrames);
        StringBuffer json = new StringBuffer(2048);
        appendDetailedThreadJson(json, target, info, includeLocks, maxFrames);
        writeGzipJson(out, json.toString(), false, "");
    }

    private static void handleDeadlock(Map args, Map out) {
        boolean includeStacks = boolArg(args, "include_stacks", true);
        int maxFrames = clamp(argInt(args, "max_frames", 64), 1, 256);

        ThreadMXBean tb = null;
        try { tb = ManagementFactory.getThreadMXBean(); } catch (Throwable ignored) {}
        if (tb == null) {
            setErr(out, "unsupported", "ThreadMXBean is unavailable on this JVM");
            return;
        }

        long[] deadIds = null;
        String detectionMode = "";
        boolean hasFindDeadlocked = false;
        try {
            Method m = ThreadMXBean.class.getMethod("findDeadlockedThreads", new Class[0]);
            deadIds = (long[]) m.invoke(tb, new Object[0]);
            hasFindDeadlocked = true;
            detectionMode = "deadlocked_threads";
        } catch (Throwable ignored) {}

        if (!hasFindDeadlocked) {
            try {
                Method m = ThreadMXBean.class.getMethod("findMonitorDeadlockedThreads", new Class[0]);
                deadIds = (long[]) m.invoke(tb, new Object[0]);
                detectionMode = "monitor_deadlocked_threads";
            } catch (Throwable t) {
                setErr(out, "unsupported", "deadlock detection unavailable on this JVM");
                return;
            }
        }

        if (deadIds == null || deadIds.length == 0) {
            StringBuffer empty = new StringBuffer(128);
            empty.append("{\"deadlocked_count\":0,\"detection_mode\":");
            appendJsonStr(empty, detectionMode);
            empty.append(",\"cycles\":[],\"threads\":[]}");
            writeGzipJson(out, empty.toString(), false, "");
            return;
        }

        Map threadsById = new HashMap();
        List all = collectAllThreads();
        for (int i = 0; i < all.size(); i++) {
            Thread t = (Thread) all.get(i);
            threadsById.put(Long.valueOf(t.getId()), t);
        }

        Map infoById = new HashMap();
        ThreadInfo[] infos = fetchThreadInfos(deadIds, true, maxFrames);
        if (infos != null) {
            for (int i = 0; i < infos.length; i++) {
                if (infos[i] != null) infoById.put(Long.valueOf(infos[i].getThreadId()), infos[i]);
            }
        }

        // Reconstruct deadlock cycles from lock_owner_id edges
        List cycles = new ArrayList();
        Set assigned = new HashSet();
        for (int i = 0; i < deadIds.length; i++) {
            Long startId = Long.valueOf(deadIds[i]);
            if (assigned.contains(startId)) continue;
            List path = new ArrayList();
            Map pos = new HashMap();
            Long cur = startId;
            while (cur != null && cur.longValue() > 0L && infoById.containsKey(cur) && !assigned.contains(cur)) {
                if (pos.containsKey(cur)) {
                    int idx = ((Integer) pos.get(cur)).intValue();
                    List cycle = new ArrayList();
                    for (int k = idx; k < path.size(); k++) {
                        Long cid = (Long) path.get(k);
                        cycle.add(cid);
                        assigned.add(cid);
                    }
                    cycles.add(cycle);
                    break;
                }
                pos.put(cur, Integer.valueOf(path.size()));
                path.add(cur);
                ThreadInfo ti = (ThreadInfo) infoById.get(cur);
                long ownerId = ti != null ? ti.getLockOwnerId() : -1L;
                cur = ownerId > 0L ? Long.valueOf(ownerId) : null;
            }
            for (int k = 0; k < path.size(); k++) {
                assigned.add(path.get(k));
            }
        }

        StringBuffer json = new StringBuffer(4096);
        json.append('{');
        json.append("\"deadlocked_count\":").append(deadIds.length);
        json.append(",\"detection_mode\":"); appendJsonStr(json, detectionMode);
        json.append(",\"cycles\":[");
        for (int i = 0; i < cycles.size(); i++) {
            if (i > 0) json.append(',');
            List cyc = (List) cycles.get(i);
            json.append('[');
            for (int j = 0; j < cyc.size(); j++) {
                if (j > 0) json.append(',');
                json.append(cyc.get(j));
            }
            json.append(']');
        }
        json.append("],\"threads\":[");
        boolean truncated = false;
        String truncatedReason = "";
        boolean first = true;
        for (int i = 0; i < deadIds.length; i++) {
            if (json.length() > MAX_JSON_CHARS) {
                truncated = true;
                truncatedReason = "output_budget";
                break;
            }
            Long tid = Long.valueOf(deadIds[i]);
            Thread t = (Thread) threadsById.get(tid);
            ThreadInfo ti = (ThreadInfo) infoById.get(tid);
            if (!first) json.append(',');
            first = false;
            appendDetailedThreadJson(json, t, ti, true, includeStacks ? maxFrames : 0);
        }
        json.append("],\"truncated\":").append(truncated);
        json.append(",\"truncated_reason\":"); appendJsonStr(json, truncatedReason);
        json.append('}');

        writeGzipJson(out, json.toString(), truncated, truncatedReason);
    }

    private static void handleInterrupt(Map args, Map out) {
        String idRaw = argStr(args, "thread_id", "").trim();
        String reason = argStr(args, "reason", "").trim();
        if (idRaw.length() == 0) {
            setErr(out, "invalid_argument", "thread_id is required");
            return;
        }
        long wantId;
        try { wantId = Long.parseLong(idRaw); } catch (Throwable t) {
            setErr(out, "invalid_argument", "invalid thread_id: " + idRaw);
            return;
        }

        Thread target = null;
        List all = collectAllThreads();
        for (int i = 0; i < all.size(); i++) {
            Thread t = (Thread) all.get(i);
            if (t.getId() == wantId) {
                target = t;
                break;
            }
        }
        if (target == null) {
            setErr(out, "thread_not_found", "thread not found: " + wantId);
            return;
        }
        String prot = protectedReason(target);
        if (prot.length() > 0) {
            setErr(out, "protected_thread", "refusing to interrupt protected thread '" + safeName(target) + "' (" + prot + ")");
            return;
        }

        String prevState = safeState(target);
        target.interrupt();
        String curState = safeState(target);
        String monitorNote = "";
        if ("BLOCKED".equals(prevState) || "BLOCKED".equals(curState)) {
            monitorNote = "Thread is BLOCKED on an intrinsic synchronized monitor; Thread.interrupt() cannot release monitor wait.";
        } else {
            monitorNote = "Interrupt flag set. Blocking sleep/wait/park/interruptible-IO operations wake up; intrinsic synchronized monitor blocks cannot be unblocked.";
        }

        StringBuffer json = new StringBuffer(512);
        json.append('{');
        json.append("\"id\":").append(target.getId());
        json.append(",\"name\":"); appendJsonStr(json, safeName(target));
        json.append(",\"previous_state\":"); appendJsonStr(json, prevState);
        json.append(",\"current_state\":"); appendJsonStr(json, curState);
        json.append(",\"interrupted\":").append(target.isInterrupted());
        json.append(",\"alive\":").append(isThreadAlive(target));
        json.append(",\"reason\":"); appendJsonStr(json, reason);
        json.append(",\"monitor_block_note\":"); appendJsonStr(json, monitorNote);
        json.append('}');

        writeGzipJson(out, json.toString(), false, "");
    }

    private static void appendDetailedThreadJson(StringBuffer json, Thread t, ThreadInfo info, boolean includeLocks, int maxFrames) {
        long tid = t != null ? t.getId() : (info != null ? info.getThreadId() : -1L);
        String name = t != null ? safeName(t) : (info != null ? info.getThreadName() : "");
        String state = t != null ? safeState(t) : (info != null && info.getThreadState() != null ? info.getThreadState().name() : "UNKNOWN");
        String group = t != null ? safeGroupName(t) : "";
        ClassLoader tccl = t != null ? safeTccl(t) : null;
        String prot = t != null ? protectedReason(t) : "";

        json.append('{');
        json.append("\"id\":").append(tid);
        json.append(",\"name\":"); appendJsonStr(json, name);
        json.append(",\"state\":"); appendJsonStr(json, state);
        json.append(",\"daemon\":").append(t != null && t.isDaemon());
        json.append(",\"priority\":").append(t != null ? t.getPriority() : 0);
        json.append(",\"alive\":").append(isThreadAlive(t));
        json.append(",\"interrupted\":").append(t != null && t.isInterrupted());
        json.append(",\"group\":"); appendJsonStr(json, group);
        json.append(",\"tccl_class\":"); appendJsonStr(json, tccl != null ? tccl.getClass().getName() : "bootstrap");
        json.append(",\"tccl_loader_id\":"); appendJsonStr(json, loaderId(tccl));
        json.append(",\"protected\":").append(prot.length() > 0);
        json.append(",\"protected_reason\":"); appendJsonStr(json, prot);
        json.append(",\"lock_name\":"); appendJsonStr(json, info != null && info.getLockName() != null ? info.getLockName() : "");
        json.append(",\"lock_owner_id\":").append(info != null ? info.getLockOwnerId() : -1L);
        json.append(",\"lock_owner_name\":"); appendJsonStr(json, info != null && info.getLockOwnerName() != null ? info.getLockOwnerName() : "");
        json.append(",\"blocked_count\":").append(info != null ? info.getBlockedCount() : 0L);
        json.append(",\"blocked_time_ms\":").append(info != null ? info.getBlockedTime() : -1L);
        json.append(",\"waited_count\":").append(info != null ? info.getWaitedCount() : 0L);
        json.append(",\"waited_time_ms\":").append(info != null ? info.getWaitedTime() : -1L);
        json.append(",\"in_native\":").append(info != null && info.isInNative());
        json.append(",\"suspended\":").append(info != null && info.isSuspended());

        json.append(",\"locked_monitors\":[");
        if (includeLocks && info != null) appendLockedMonitors(json, info);
        json.append("],\"locked_synchronizers\":[");
        if (includeLocks && info != null) appendLockedSynchronizers(json, info);
        json.append(']');

        StackTraceElement[] frames = null;
        if (info != null) {
            try { frames = info.getStackTrace(); } catch (Throwable ignored) {}
        }
        if ((frames == null || frames.length == 0) && t != null && maxFrames > 0) {
            try { frames = t.getStackTrace(); } catch (Throwable ignored) {}
        }
        int totalFrames = frames != null ? frames.length : 0;
        int limit = maxFrames > 0 ? Math.min(totalFrames, maxFrames) : 0;
        json.append(",\"total_frames\":").append(totalFrames);
        json.append(",\"frames_truncated\":").append(totalFrames > maxFrames && maxFrames > 0);
        json.append(",\"frames\":[");
        for (int i = 0; i < limit; i++) {
            StackTraceElement f = frames[i];
            if (i > 0) json.append(',');
            json.append('{');
            json.append("\"index\":").append(i);
            json.append(",\"class_name\":"); appendJsonStr(json, f.getClassName());
            json.append(",\"method_name\":"); appendJsonStr(json, f.getMethodName());
            json.append(",\"file_name\":"); appendJsonStr(json, f.getFileName() != null ? f.getFileName() : "");
            json.append(",\"line_number\":").append(f.getLineNumber());
            json.append(",\"native_method\":").append(f.isNativeMethod());
            json.append('}');
        }
        json.append("]}");
    }

    private static void appendLockedMonitors(StringBuffer json, ThreadInfo info) {
        try {
            Method m = ThreadInfo.class.getMethod("getLockedMonitors", new Class[0]);
            Object arr = m.invoke(info, new Object[0]);
            if (arr == null) return;
            int len = Array.getLength(arr);
            boolean first = true;
            for (int i = 0; i < len; i++) {
                Object mi = Array.get(arr, i);
                if (mi == null) continue;
                if (!first) json.append(',');
                first = false;
                String cls = invokeStr(mi, "getClassName");
                int idHash = invokeInt(mi, "getIdentityHashCode");
                int stackDepth = invokeInt(mi, "getLockedStackDepth");
                json.append('{');
                json.append("\"class_name\":"); appendJsonStr(json, cls);
                json.append(",\"identity_hash_hex\":"); appendJsonStr(json, Integer.toHexString(idHash));
                json.append(",\"stack_depth\":").append(stackDepth);
                json.append('}');
            }
        } catch (Throwable ignored) {}
    }

    private static void appendLockedSynchronizers(StringBuffer json, ThreadInfo info) {
        try {
            Method m = ThreadInfo.class.getMethod("getLockedSynchronizers", new Class[0]);
            Object arr = m.invoke(info, new Object[0]);
            if (arr == null) return;
            int len = Array.getLength(arr);
            boolean first = true;
            for (int i = 0; i < len; i++) {
                Object li = Array.get(arr, i);
                if (li == null) continue;
                if (!first) json.append(',');
                first = false;
                String cls = invokeStr(li, "getClassName");
                int idHash = invokeInt(li, "getIdentityHashCode");
                json.append('{');
                json.append("\"class_name\":"); appendJsonStr(json, cls);
                json.append(",\"identity_hash_hex\":"); appendJsonStr(json, Integer.toHexString(idHash));
                json.append('}');
            }
        } catch (Throwable ignored) {}
    }

    private static ThreadInfo fetchThreadInfo(long id, boolean includeLocks, int maxFrames) {
        ThreadInfo[] arr = fetchThreadInfos(new long[] { id }, includeLocks, maxFrames);
        if (arr != null && arr.length > 0 && arr[0] != null) return arr[0];
        return null;
    }

    private static ThreadInfo[] fetchThreadInfos(long[] ids, boolean includeLocks, int maxFrames) {
        try {
            ThreadMXBean tb = ManagementFactory.getThreadMXBean();
            if (includeLocks) {
                try {
                    Method m = ThreadMXBean.class.getMethod("getThreadInfo",
                            new Class[] { long[].class, Boolean.TYPE, Boolean.TYPE });
                    Object res = m.invoke(tb, new Object[] { ids, Boolean.TRUE, Boolean.TRUE });
                    if (res instanceof ThreadInfo[]) return (ThreadInfo[]) res;
                } catch (Throwable ignored) {}
            }
            return tb.getThreadInfo(ids, maxFrames);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static String protectedReason(Thread t) {
        if (t == null) return "";
        if (t == Thread.currentThread()) return "current_request_thread";
        ThreadGroup g = null;
        try { g = t.getThreadGroup(); } catch (Throwable ignored) {}
        if (g == null) return "jvm_internal_no_group";
        if (g.getParent() == null && "system".equalsIgnoreCase(g.getName())) return "system_thread_group";
        if ("InnocuousThreadGroup".equals(g.getName())) return "system_thread_group";
        String name = safeName(t);
        if (name.startsWith("nio-mux-")
                || name.startsWith("nio-bridge-")
                || name.startsWith("reactor-bridge-")
                || name.startsWith("proc-guard")) {
            return "transport_thread";
        }
        if ("Reference Handler".equals(name)
                || "Finalizer".equals(name)
                || "Signal Dispatcher".equals(name)
                || "Attach Listener".equals(name)
                || "Notification Thread".equals(name)
                || "Common-Cleaner".equals(name)
                || "VM Thread".equals(name)
                || "VM Periodic Task Thread".equals(name)
                || "Service Thread".equals(name)
                || "Sweeper thread".equals(name)
                || "DestroyJavaVM".equals(name)
                || name.startsWith("GC Task Thread")
                || name.startsWith("G1 ")
                || name.startsWith("C1 CompilerThread")
                || name.startsWith("C2 CompilerThread")
                || name.startsWith("JVMCI")) {
            return "jvm_core_thread";
        }
        if (name.indexOf("Acceptor") >= 0
                || name.indexOf("Poller") >= 0
                || name.indexOf("-acceptor-") >= 0
                || name.indexOf("-selector-") >= 0
                || (name.startsWith("XNIO-") && name.indexOf("Accept") >= 0)
                || name.startsWith("ContainerBackgroundProcessor")
                || name.startsWith("Catalina-utility")) {
            return "container_infrastructure_thread";
        }
        return "";
    }

    private static List collectAllThreads() {
        Map byId = new HashMap();
        try {
            ThreadGroup g = Thread.currentThread().getThreadGroup();
            while (g != null && g.getParent() != null) g = g.getParent();
            if (g != null) {
                int cap = Math.max(64, g.activeCount() * 2 + 32);
                Thread[] buf = new Thread[cap];
                int n = g.enumerate(buf, true);
                for (int i = 0; i < n; i++) {
                    if (buf[i] != null) byId.put(Long.valueOf(buf[i].getId()), buf[i]);
                }
            }
        } catch (Throwable ignored) {}
        try {
            Map traces = Thread.getAllStackTraces();
            Iterator it = traces.keySet().iterator();
            while (it.hasNext()) {
                Thread t = (Thread) it.next();
                if (t != null) byId.put(Long.valueOf(t.getId()), t);
            }
        } catch (Throwable ignored) {}
        return new ArrayList(byId.values());
    }

    private static void sortRows(List rows, String sortBy) {
        int n = rows.size();
        for (int i = 0; i < n; i++) {
            int best = i;
            Object[] bestRow = (Object[]) rows.get(i);
            for (int j = i + 1; j < n; j++) {
                Object[] cur = (Object[]) rows.get(j);
                if (compareRows(cur, bestRow, sortBy) < 0) {
                    best = j;
                    bestRow = cur;
                }
            }
            if (best != i) {
                Object tmp = rows.get(i);
                rows.set(i, rows.get(best));
                rows.set(best, tmp);
            }
        }
    }

    private static int compareRows(Object[] a, Object[] b, String sortBy) {
        if ("name".equals(sortBy)) {
            int c = ((String) a[2]).compareToIgnoreCase((String) b[2]);
            if (c != 0) return c;
        } else if ("cpu_time".equals(sortBy)) {
            long ca = ((Long) a[1]).longValue();
            long cb = ((Long) b[1]).longValue();
            if (ca != cb) return ca > cb ? -1 : 1;
        }
        long ida = ((Thread) a[0]).getId();
        long idb = ((Thread) b[0]).getId();
        return ida < idb ? -1 : (ida > idb ? 1 : 0);
    }

    private static String loaderId(ClassLoader cl) {
        if (cl == null) return "bootstrap@0:0";
        int hash = System.identityHashCode(cl);
        int parentHash = 0;
        try {
            ClassLoader p = cl.getParent();
            if (p != null) parentHash = System.identityHashCode(p);
        } catch (Throwable ignored) {}
        return cl.getClass().getName() + "@" + Integer.toHexString(hash) + ":" + Integer.toHexString(parentHash);
    }

    private static ClassLoader safeTccl(Thread t) {
        try { return t.getContextClassLoader(); } catch (Throwable ignored) { return null; }
    }

    private static boolean isThreadAlive(Thread t) {
        if (t == null) return false;
        Thread.State s = t.getState();
        return s != Thread.State.NEW && s != Thread.State.TERMINATED;
    }

    private static String safeName(Thread t) {
        try {
            String n = t.getName();
            return n != null ? n : "";
        } catch (Throwable ignored) {
            return "";
        }
    }

    private static String safeState(Thread t) {
        try {
            Thread.State s = t.getState();
            return s != null ? s.name() : "UNKNOWN";
        } catch (Throwable ignored) {
            return "UNKNOWN";
        }
    }

    private static String safeGroupName(Thread t) {
        try {
            ThreadGroup g = t.getThreadGroup();
            return g != null && g.getName() != null ? g.getName() : "";
        } catch (Throwable ignored) {
            return "";
        }
    }

    private static String invokeStr(Object target, String method) {
        try {
            Object v = target.getClass().getMethod(method, new Class[0]).invoke(target, new Object[0]);
            return v != null ? String.valueOf(v) : "";
        } catch (Throwable ignored) {
            return "";
        }
    }

    private static int invokeInt(Object target, String method) {
        try {
            Object v = target.getClass().getMethod(method, new Class[0]).invoke(target, new Object[0]);
            if (v instanceof Number) return ((Number) v).intValue();
        } catch (Throwable ignored) {}
        return 0;
    }

    private static void writeGzipJson(Map out, String json, boolean truncated, String truncatedReason) {
        try {
            byte[] raw = json.getBytes("UTF-8");
            ByteArrayOutputStream bos = new ByteArrayOutputStream();
            GZIPOutputStream gos = new GZIPOutputStream(bos);
            gos.write(raw);
            gos.finish();
            gos.close();
            out.put("ok", "1");
            out.put("z", "g");
            out.put("d", bos.toByteArray());
            if (truncated) {
                out.put("truncated", "1");
                if (truncatedReason != null && truncatedReason.length() > 0) {
                    out.put("truncated_reason", truncatedReason);
                }
            }
        } catch (Throwable t) {
            setErr(out, "encode_error", "failed to compress threads JSON: " + safeMsg(t));
        }
    }

    private static void appendJsonStr(StringBuffer sb, String s) {
        if (s == null) {
            sb.append("\"\"");
            return;
        }
        sb.append('"');
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            switch (c) {
                case '"': sb.append("\\\""); break;
                case '\\': sb.append("\\\\"); break;
                case '\b': sb.append("\\b"); break;
                case '\f': sb.append("\\f"); break;
                case '\n': sb.append("\\n"); break;
                case '\r': sb.append("\\r"); break;
                case '\t': sb.append("\\t"); break;
                default:
                    if (c < 0x20) {
                        sb.append("\\u00");
                        String hex = Integer.toHexString(c);
                        if (hex.length() == 1) sb.append('0');
                        sb.append(hex);
                    } else {
                        sb.append(c);
                    }
            }
        }
        sb.append('"');
    }

    private static int clamp(int v, int lo, int hi) {
        if (v < lo) return lo;
        if (v > hi) return hi;
        return v;
    }

    private static boolean boolArg(Map args, String key, boolean def) {
        String v = argStr(args, key, "").trim();
        if (v.length() == 0) return def;
        return "1".equals(v) || "true".equalsIgnoreCase(v);
    }

    private static int argInt(Map args, String key, int def) {
        String v = argStr(args, key, "").trim();
        if (v.length() == 0) return def;
        try { return Integer.parseInt(v); } catch (Throwable t) { return def; }
    }

    private static String argStr(Map args, String key, String def) {
        if (args == null) return def;
        Object val;
        try { val = args.get(key); } catch (Throwable t) { return def; }
        if (val == null) return def;
        if (val instanceof byte[]) {
            try { return new String((byte[]) val, "UTF-8"); } catch (Throwable t) { return def; }
        }
        try { return String.valueOf(val); } catch (Throwable t) { return def; }
    }

    private static String safeMsg(Throwable t) {
        if (t == null) return "";
        try {
            String m = t.getMessage();
            return m != null ? m : "";
        } catch (Throwable ignored) {
            return "";
        }
    }

    private static void setErr(Map out, String code, String message) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", message != null && message.length() > 0 ? message : code);
    }
}
