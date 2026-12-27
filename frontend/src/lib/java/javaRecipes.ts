import type {
  JavaExecParentSpec,
  JavaScriptedPluginArgInput,
  PluginArgDefinition,
  PluginArgOption,
  PluginArgType,
} from '../../types.ts';

export type JavaRecipeCategory = 'recon' | 'security' | 'datasource' | 'spring' | 'runtime';

export type JavaRecipeNameKey =
  | 'je.recipe_code_source_name'
  | 'je.recipe_agent_detector_name'
  | 'je.recipe_jdbc_datasource_name'
  | 'je.recipe_spring_env_name'
  | 'je.recipe_classloader_webcontext_name'
  | 'je.recipe_top_threads_name';

export type JavaRecipeDescKey =
  | 'je.recipe_code_source_desc'
  | 'je.recipe_agent_detector_desc'
  | 'je.recipe_jdbc_datasource_desc'
  | 'je.recipe_spring_env_desc'
  | 'je.recipe_classloader_webcontext_desc'
  | 'je.recipe_top_threads_desc';

export interface JavaExecRecipe {
  id: string;
  nameKey: JavaRecipeNameKey;
  descKey: JavaRecipeDescKey;
  category: JavaRecipeCategory;
  defaultParams?: Record<string, string>;
  source: string;
}

export interface JavaScriptedPlugin {
  id: string;
  name: string;
  description: string;
  source: string;
  method?: string;
  parent_spec?: JavaExecParentSpec;
  target_release?: number;
  args_schema: PluginArgDefinition[];
  created_at: string;
  updated_at?: string;
}

export interface StorageLike {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem?(key: string): void;
}

export const SCRIPTED_PLUGINS_STORAGE_KEY = 'noone:java_scripted_plugins:v1';
export const LEGACY_TYPO_SCRIPTED_PLUGINS_STORAGE_KEY = 'noone:scripted_plugins:v1';
export const SCRIPTED_PLUGINS_SKIPPED_BACKUP_KEY = 'noone:java_scripted_plugins:skipped_backup_v1';
export const SCRIPTED_PLUGINS_CHANGED_EVENT = 'noone:java-scripted-plugins-changed';

export const JAVA_EXEC_RECIPES: readonly JavaExecRecipe[] = [
  {
    id: 'code_source_locator',
    nameKey: 'je.recipe_code_source_name',
    descKey: 'je.recipe_code_source_desc',
    category: 'recon',
    defaultParams: { class_name: 'javax.servlet.http.HttpServlet' },
    source: `import java.net.URL;
import java.security.CodeSource;
import java.security.ProtectionDomain;

String target = params.get("class_name");
if (target == null || target.trim().length() == 0) {
    target = "javax.servlet.http.HttpServlet";
}
target = target.trim();
ClassLoader tccl = Thread.currentThread().getContextClassLoader();
Class<?> cls = null;
String resolvedBy = "TCCL";
try {
    cls = Class.forName(target, false, tccl);
} catch (Throwable t1) {
    try {
        cls = Class.forName(target, false, ClassLoader.getSystemClassLoader());
        resolvedBy = "SystemClassLoader";
    } catch (Throwable t2) {
        return "Class not found: " + target + " (" + t1.getClass().getName() + ": " + t1.getMessage() + ")";
    }
}

StringBuilder sb = new StringBuilder();
sb.append("Class: ").append(cls.getName()).append("\\n");
sb.append("ResolvedVia: ").append(resolvedBy).append("\\n");
ClassLoader cl = cls.getClassLoader();
sb.append("ClassLoader: ").append(cl == null ? "<Bootstrap>" : cl.getClass().getName() + "@" + Integer.toHexString(System.identityHashCode(cl))).append("\\n");
ProtectionDomain pd = cls.getProtectionDomain();
CodeSource cs = pd != null ? pd.getCodeSource() : null;
sb.append("CodeSource: ").append(cs != null && cs.getLocation() != null ? cs.getLocation().toString() : "<none>").append("\\n");
String resPath = target.replace('.', '/') + ".class";
URL resUrl = (cl != null ? cl : ClassLoader.getSystemClassLoader()).getResource(resPath);
sb.append("ResourceURL: ").append(resUrl != null ? resUrl.toString() : "<unavailable>").append("\\n");
sb.append("LoaderChain:\\n");
ClassLoader cur = cl;
int depth = 0;
while (cur != null && depth < 16) {
    sb.append("  [").append(depth++).append("] ").append(cur.getClass().getName())
      .append("@").append(Integer.toHexString(System.identityHashCode(cur))).append("\\n");
    cur = cur.getParent();
}
sb.append("  [").append(depth).append("] <Bootstrap>\\n");
System.out.print(sb.toString());
return sb.toString();`,
  },
  {
    id: 'agent_detector',
    nameKey: 'je.recipe_agent_detector_name',
    descKey: 'je.recipe_agent_detector_desc',
    category: 'security',
    source: `import java.lang.management.ManagementFactory;
import java.util.List;
import java.util.Map;
import java.util.Properties;

StringBuilder sb = new StringBuilder();
List<String> inputArgs = ManagementFactory.getRuntimeMXBean().getInputArguments();
sb.append("=== JVM Agent & Instrumentation Flags ===\\n");
int agentFlagCount = 0;
for (int i = 0; i < inputArgs.size(); i++) {
    String arg = inputArgs.get(i);
    String lower = arg.toLowerCase();
    if (lower.startsWith("-javaagent:") || lower.startsWith("-agentlib:")
            || lower.startsWith("-agentpath:") || lower.startsWith("-xbootclasspath")
            || lower.contains("rasp") || lower.contains("iast") || lower.contains("arthas")) {
        sb.append("  ").append(arg).append("\\n");
        agentFlagCount++;
    }
}
if (agentFlagCount == 0) {
    sb.append("  (none detected in RuntimeMXBean inputArguments)\\n");
}

String[] markers = new String[] {
    "com/baidu/openrasp/Agent.class",
    "com/jrasp/agent/Agent.class",
    "io/dongtai/iast/agent/Agent.class",
    "com/taobao/arthas/core/Arthas.class",
    "org/apache/skywalking/apm/agent/SkyWalkingAgent.class",
    "com/navercorp/pinpoint/bootstrap/PinpointBootStrap.class",
    "datadog/trace/bootstrap/Agent.class",
    "com/newrelic/bootstrap/BootstrapAgent.class",
    "net/bytebuddy/agent/ByteBuddyAgent.class",
    "com/contrastsecurity/agent/ContrastAgent.class"
};
sb.append("\\n=== Known RASP / APM / Agent Resource Probes ===\\n");
ClassLoader cl = Thread.currentThread().getContextClassLoader();
if (cl == null) cl = ClassLoader.getSystemClassLoader();
int hits = 0;
for (int i = 0; i < markers.length; i++) {
    java.net.URL u = cl.getResource(markers[i]);
    if (u == null) {
        u = ClassLoader.getSystemResource(markers[i]);
    }
    if (u != null) {
        sb.append("  [FOUND] ").append(markers[i]).append(" -> ").append(u.toString()).append("\\n");
        hits++;
    }
}
if (hits == 0) {
    sb.append("  (no known agent marker resources matched on classpath)\\n");
}

sb.append("\\n=== Security / Agent System Properties ===\\n");
Properties props = System.getProperties();
for (Map.Entry<Object, Object> entry : props.entrySet()) {
    String k = String.valueOf(entry.getKey());
    String kl = k.toLowerCase();
    if (kl.contains("agent") || kl.contains("rasp") || kl.contains("iast")
            || kl.contains("security.manager") || kl.contains("attach")) {
        sb.append("  ").append(k).append(" = ").append(String.valueOf(entry.getValue())).append("\\n");
    }
}
System.out.print(sb.toString());
return sb.toString();`,
  },
  {
    id: 'jdbc_datasource_enum',
    nameKey: 'je.recipe_jdbc_datasource_name',
    descKey: 'je.recipe_jdbc_datasource_desc',
    category: 'datasource',
    source: `import java.sql.Driver;
import java.sql.DriverManager;
import java.util.Enumeration;
import java.util.Map;
import java.util.Properties;

StringBuilder sb = new StringBuilder();
sb.append("=== Registered JDBC Drivers ===\\n");
Enumeration<Driver> drivers = DriverManager.getDrivers();
int drvCount = 0;
while (drivers.hasMoreElements()) {
    Driver d = drivers.nextElement();
    drvCount++;
    sb.append("  [").append(drvCount).append("] ").append(d.getClass().getName())
      .append(" v").append(d.getMajorVersion()).append(".").append(d.getMinorVersion())
      .append(" (loader=").append(d.getClass().getClassLoader()).append(")\\n");
}
if (drvCount == 0) {
    sb.append("  (no DriverManager drivers registered)\\n");
}

sb.append("\\n=== JNDI java:comp/env/jdbc Bindings ===\\n");
try {
    Class<?> icCls = Class.forName("javax.naming.InitialContext");
    Object ic = icCls.getDeclaredConstructor().newInstance();
    Object ne = icCls.getMethod("listBindings", String.class).invoke(ic, "java:comp/env/jdbc");
    java.lang.reflect.Method hasMore = ne.getClass().getMethod("hasMore");
    java.lang.reflect.Method next = ne.getClass().getMethod("next");
    int jndiCount = 0;
    while (Boolean.TRUE.equals(hasMore.invoke(ne))) {
        Object binding = next.invoke(ne);
        Object bName = binding.getClass().getMethod("getName").invoke(binding);
        Object bObj = binding.getClass().getMethod("getObject").invoke(binding);
        sb.append("  jdbc/").append(bName).append(" -> ").append(bObj == null ? "null" : bObj.getClass().getName()).append("\\n");
        if (bObj != null) {
            String[] getters = new String[] { "getJdbcUrl", "getUrl", "getURL", "getUsername", "getUser", "getPassword", "getDriverClassName" };
            for (int g = 0; g < getters.length; g++) {
                try {
                    Object val = bObj.getClass().getMethod(getters[g]).invoke(bObj);
                    if (val != null) {
                        sb.append("    ").append(getters[g]).append(": ").append(val).append("\\n");
                    }
                } catch (Throwable ignored) {}
            }
        }
        jndiCount++;
    }
    if (jndiCount == 0) {
        sb.append("  (no JNDI jdbc bindings)\\n");
    }
} catch (Throwable t) {
    sb.append("  (JNDI unavailable: ").append(t.getClass().getSimpleName()).append(")\\n");
}

sb.append("\\n=== Datasource System Properties & Env ===\\n");
Properties props = System.getProperties();
for (Map.Entry<Object, Object> e : props.entrySet()) {
    String k = String.valueOf(e.getKey());
    String kl = k.toLowerCase();
    if (kl.contains("jdbc") || kl.contains("datasource") || kl.contains("druid") || kl.contains("hikari") || kl.contains("database")) {
        sb.append("  [prop] ").append(k).append(" = ").append(e.getValue()).append("\\n");
    }
}
for (Map.Entry<String, String> e : System.getenv().entrySet()) {
    String kl = e.getKey().toLowerCase();
    if (kl.contains("jdbc") || kl.contains("db_") || kl.contains("datasource") || kl.contains("mysql") || kl.contains("postgres") || kl.contains("oracle") || kl.contains("redis")) {
        sb.append("  [env] ").append(e.getKey()).append(" = ").append(e.getValue()).append("\\n");
    }
}
System.out.print(sb.toString());
return sb.toString();`,
  },
  {
    id: 'spring_env_reader',
    nameKey: 'je.recipe_spring_env_name',
    descKey: 'je.recipe_spring_env_desc',
    category: 'spring',
    defaultParams: { filter: '' },
    source: `import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.util.Iterator;
import java.util.LinkedHashSet;
import java.util.Map;
import java.util.Set;

String filter = params.get("filter");
String needle = filter != null ? filter.trim().toLowerCase() : "";
StringBuilder sb = new StringBuilder();
Set<Object> envs = new LinkedHashSet<Object>();

try {
    Class<?> holderCls = Class.forName("org.springframework.web.context.request.RequestContextHolder");
    Object attrs = holderCls.getMethod("getRequestAttributes").invoke(null);
    if (attrs != null) {
        Object req = attrs.getClass().getMethod("getRequest").invoke(attrs);
        Object sctx = req.getClass().getMethod("getServletContext").invoke(req);
        java.util.Enumeration<?> names = (java.util.Enumeration<?>) sctx.getClass().getMethod("getAttributeNames").invoke(sctx);
        while (names != null && names.hasMoreElements()) {
            String n = String.valueOf(names.nextElement());
            Object v = sctx.getClass().getMethod("getAttribute", String.class).invoke(sctx, n);
            if (v != null && v.getClass().getName().contains("ApplicationContext")) {
                try {
                    Object env = v.getClass().getMethod("getEnvironment").invoke(v);
                    if (env != null) envs.add(env);
                } catch (Throwable ignored) {}
            }
        }
    }
} catch (Throwable ignored) {}

try {
    Class<?> liveCls = Class.forName("org.springframework.boot.admin.SpringApplicationAdminMXBeanRegistrar");
    if (liveCls != null) {
        sb.append("[Spring Boot detected]\\n");
    }
} catch (Throwable ignored) {}

if (envs.isEmpty()) {
    sb.append("=== No active Spring Environment discovered in target JVM ===\\n");
} else {
    for (Object env : envs) {
        sb.append("=== Spring Environment: ").append(env.getClass().getName()).append(" ===\\n");
        try {
            Object sources = env.getClass().getMethod("getPropertySources").invoke(env);
            Iterator<?> it = ((Iterable<?>) sources).iterator();
            while (it.hasNext()) {
                Object ps = it.next();
                String psName = String.valueOf(ps.getClass().getMethod("getName").invoke(ps));
                String psLower = psName.toLowerCase();
                if (psLower.contains("systemproperties") || psLower.contains("systemenvironment") || psLower.equals("configurationproperties")) {
                    continue;
                }
                try {
                    Method getNames = ps.getClass().getMethod("getPropertyNames");
                    String[] propNames = (String[]) getNames.invoke(ps);
                    int matched = 0;
                    StringBuilder psBuf = new StringBuilder();
                    for (int i = 0; i < propNames.length; i++) {
                        String key = propNames[i];
                        Object val = ps.getClass().getMethod("getProperty", String.class).invoke(ps, key);
                        String valStr = String.valueOf(val);
                        if (needle.length() == 0 || key.toLowerCase().contains(needle) || valStr.toLowerCase().contains(needle)) {
                            psBuf.append("  ").append(key).append(" = ").append(valStr).append("\\n");
                            matched++;
                        }
                    }
                    if (matched > 0) {
                        sb.append("-- PropertySource: ").append(psName).append(" (").append(matched).append(") --\\n");
                        sb.append(psBuf);
                    }
                } catch (Throwable ignored) {}
            }
        } catch (Throwable t) {
            sb.append("  error reading PropertySources: ").append(t).append("\\n");
        }
    }
}
System.out.print(sb.toString());
return sb.toString();`,
  },
  {
    id: 'classloader_webcontext_enum',
    nameKey: 'je.recipe_classloader_webcontext_name',
    descKey: 'je.recipe_classloader_webcontext_desc',
    category: 'runtime',
    source: `import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
import java.net.URLClassLoader;
import java.util.IdentityHashMap;
import java.util.Map;

Map<ClassLoader, String> loaders = new IdentityHashMap<ClassLoader, String>();
for (Thread th : Thread.getAllStackTraces().keySet()) {
    ClassLoader cl = th.getContextClassLoader();
    while (cl != null) {
        if (!loaders.containsKey(cl)) {
            loaders.put(cl, th.getName());
        }
        cl = cl.getParent();
    }
}

StringBuilder sb = new StringBuilder();
sb.append("=== Discovered ClassLoaders (").append(loaders.size()).append(") ===\\n");
int idx = 0;
for (Map.Entry<ClassLoader, String> entry : loaders.entrySet()) {
    ClassLoader cl = entry.getKey();
    idx++;
    String id = cl.getClass().getName() + "@" + Integer.toHexString(System.identityHashCode(cl));
    sb.append("[").append(idx).append("] ").append(id).append(" (seen on thread: ").append(entry.getValue()).append(")\\n");
    if (cl.getParent() != null) {
        sb.append("    parent: ").append(cl.getParent().getClass().getName())
          .append("@").append(Integer.toHexString(System.identityHashCode(cl.getParent()))).append("\\n");
    }
    if (cl instanceof URLClassLoader) {
        URL[] urls = ((URLClassLoader) cl).getURLs();
        sb.append("    urls: ").append(urls.length);
        int limit = Math.min(urls.length, 5);
        for (int i = 0; i < limit; i++) {
            sb.append("\\n      - ").append(urls[i]);
        }
        if (urls.length > limit) {
            sb.append("\\n      ... (+").append(urls.length - limit).append(" more)");
        }
        sb.append("\\n");
    }
    try {
        Method getResources = cl.getClass().getMethod("getResources");
        Object resources = getResources.invoke(cl);
        if (resources != null) {
            Method getContext = resources.getClass().getMethod("getContext");
            Object ctx = getContext.invoke(resources);
            if (ctx != null) {
                Object path = ctx.getClass().getMethod("getPath").invoke(ctx);
                Object docBase = ctx.getClass().getMethod("getDocBase").invoke(ctx);
                sb.append("    [WebContext] path=").append(path).append(" docBase=").append(docBase).append("\\n");
            }
        }
    } catch (Throwable ignored) {}
    try {
        Field ctxField = cl.getClass().getDeclaredField("_context");
        ctxField.setAccessible(true);
        Object ctx = ctxField.get(cl);
        if (ctx != null) {
            sb.append("    [JettyContext] ").append(ctx.getClass().getName()).append("\\n");
        }
    } catch (Throwable ignored) {}
}
System.out.print(sb.toString());
return sb.toString();`,
  },
  {
    id: 'top_cpu_blocked_threads',
    nameKey: 'je.recipe_top_threads_name',
    descKey: 'je.recipe_top_threads_desc',
    category: 'runtime',
    defaultParams: { top: '10' },
    source: `import java.lang.management.ManagementFactory;
import java.lang.management.ThreadInfo;
import java.lang.management.ThreadMXBean;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Comparator;
import java.util.List;

int topN = 10;
try {
    String topRaw = params.get("top");
    if (topRaw != null && topRaw.trim().length() > 0) {
        topN = Math.max(1, Math.min(50, Integer.parseInt(topRaw.trim())));
    }
} catch (Throwable ignored) {}

ThreadMXBean bean = ManagementFactory.getThreadMXBean();
boolean cpuSupported = bean.isThreadCpuTimeSupported() && bean.isThreadCpuTimeEnabled();
long[] deadlocked = bean.findDeadlockedThreads();
ThreadInfo[] infos = bean.dumpAllThreads(true, true);

List<long[]> ranked = new ArrayList<long[]>();
for (int i = 0; i < infos.length; i++) {
    ThreadInfo ti = infos[i];
    if (ti == null) continue;
    long cpuNs = cpuSupported ? Math.max(0L, bean.getThreadCpuTime(ti.getThreadId())) : 0L;
    long blockedFlag = (ti.getThreadState() == Thread.State.BLOCKED) ? 1L : 0L;
    ranked.add(new long[] { i, blockedFlag, cpuNs });
}

Collections.sort(ranked, new Comparator<long[]>() {
    public int compare(long[] a, long[] b) {
        if (a[1] != b[1]) return a[1] > b[1] ? -1 : 1;
        if (a[2] != b[2]) return a[2] > b[2] ? -1 : 1;
        return 0;
    }
});

StringBuilder sb = new StringBuilder();
sb.append("Total Threads: ").append(infos.length);
sb.append(" | Deadlocked: ").append(deadlocked == null ? 0 : deadlocked.length);
sb.append(" | CPU Time Supported: ").append(cpuSupported).append("\\n\\n");

int show = Math.min(topN, ranked.size());
for (int k = 0; k < show; k++) {
    long[] entry = ranked.get(k);
    ThreadInfo ti = infos[(int) entry[0]];
    long cpuMs = entry[2] / 1000000L;
    sb.append("#").append(ti.getThreadId()).append(" \\"").append(ti.getThreadName()).append("\\" ")
      .append(ti.getThreadState()).append(" cpu=").append(cpuMs).append("ms");
    if (ti.getLockName() != null) {
        sb.append(" lock=").append(ti.getLockName());
        if (ti.getLockOwnerName() != null) {
            sb.append(" owner=#").append(ti.getLockOwnerId()).append(" ").append(ti.getLockOwnerName());
        }
    }
    sb.append("\\n");
    StackTraceElement[] frames = ti.getStackTrace();
    int maxFrames = Math.min(frames.length, 6);
    for (int f = 0; f < maxFrames; f++) {
        sb.append("    at ").append(frames[f].toString()).append("\\n");
    }
}
System.out.print(sb.toString());
return sb.toString();`,
  },
];

const VALID_ARG_TYPES = new Set<PluginArgType>([
  'string',
  'textarea',
  'select',
  'number',
  'boolean',
]);

function resolveStorage(custom?: StorageLike): StorageLike | null {
  if (custom) return custom;
  if (typeof globalThis !== 'undefined' && 'localStorage' in globalThis) {
    try {
      return globalThis.localStorage;
    } catch {
      return null;
    }
  }
  return null;
}

function normalizePluginArgOptions(raw: unknown): PluginArgOption[] | undefined {
  if (!Array.isArray(raw) || raw.length === 0) return undefined;
  const seen = new Set<string>();
  const out: PluginArgOption[] = [];
  for (const item of raw) {
    if (typeof item === 'string') {
      const val = item.trim();
      if (!val || seen.has(val)) continue;
      seen.add(val);
      out.push({ value: val });
    } else if (item && typeof item === 'object') {
      const obj = item as Record<string, unknown>;
      const rawVal = typeof obj.value === 'string' ? obj.value.trim() : '';
      const rawLabel = typeof obj.label === 'string' ? obj.label.trim() : '';
      const val = rawVal || rawLabel;
      if (!val || seen.has(val)) continue;
      seen.add(val);
      out.push(rawLabel && rawLabel !== val ? { value: val, label: rawLabel } : { value: val });
    }
  }
  return out.length > 0 ? out : undefined;
}

export interface ScriptPluginParamDraft {
  key: string;
  label: string;
  type: PluginArgType;
  defaultValue: string;
  options: string;
  placeholder?: string;
  description?: string;
  required: boolean;
}

export function createEmptyScriptPluginParamDraft(): ScriptPluginParamDraft {
  return {
    key: '',
    label: '',
    type: 'string',
    defaultValue: '',
    options: '',
    required: false,
  };
}

export function pluginArgsSchemaToDrafts(
  argsSchema: readonly PluginArgDefinition[] | undefined | null
): ScriptPluginParamDraft[] {
  if (!argsSchema || argsSchema.length === 0) return [];
  return argsSchema.map((arg) => ({
    key: arg.key,
    label: arg.label,
    type: arg.type,
    defaultValue: arg.default ?? '',
    options: (arg.options ?? [])
      .map((opt: string | PluginArgOption) => (typeof opt === 'string' ? opt : opt.value))
      .map((val) => val.trim())
      .filter((val) => val.length > 0)
      .join(', '),
    placeholder: arg.placeholder,
    description: arg.description,
    required: Boolean(arg.required),
  }));
}

export function serializeScriptPluginParamDrafts(
  drafts: readonly ScriptPluginParamDraft[]
): JavaScriptedPluginArgInput[] {
  return drafts
    .filter((row) => row.key.trim().length > 0)
    .map((row) => {
      const key = row.key.trim();
      const label = row.label.trim() || key;
      const defaultValue = row.defaultValue.trim();
      const placeholder = row.placeholder?.trim();
      const description = row.description?.trim();
      const parsedOptions =
        row.type === 'select'
          ? row.options
              .split(',')
              .map((opt) => opt.trim())
              .filter((opt) => opt.length > 0)
          : undefined;
      return {
        key,
        label,
        type: row.type,
        ...(defaultValue ? { default: defaultValue } : {}),
        ...(row.required ? { required: true } : {}),
        ...(placeholder ? { placeholder } : {}),
        ...(description ? { description } : {}),
        ...(parsedOptions && parsedOptions.length > 0 ? { options: parsedOptions } : {}),
      };
    });
}

export function normalizeScriptedPluginArgsSchema(
  defs:
    | readonly Partial<Omit<PluginArgDefinition, 'options'> & { options?: unknown }>[]
    | undefined
    | null
): PluginArgDefinition[] {
  if (!Array.isArray(defs)) return [];
  const seen = new Set<string>();
  const out: PluginArgDefinition[] = [];
  for (const raw of defs) {
    if (!raw || typeof raw !== 'object') continue;
    const key = typeof raw.key === 'string' ? raw.key.trim() : '';
    if (!key || seen.has(key)) continue;
    seen.add(key);
    const type: PluginArgType =
      typeof raw.type === 'string' && VALID_ARG_TYPES.has(raw.type as PluginArgType)
        ? (raw.type as PluginArgType)
        : 'string';
    const label = typeof raw.label === 'string' && raw.label.trim() ? raw.label.trim() : key;
    const options = normalizePluginArgOptions(raw.options);
    const def: PluginArgDefinition = {
      key,
      type,
      label,
      ...(typeof raw.description === 'string' && raw.description.trim()
        ? { description: raw.description.trim() }
        : {}),
      ...(typeof raw.placeholder === 'string' && raw.placeholder.trim()
        ? { placeholder: raw.placeholder.trim() }
        : {}),
      ...(raw.required ? { required: true } : {}),
      ...(raw.default !== undefined && raw.default !== null && String(raw.default) !== ''
        ? { default: String(raw.default) }
        : {}),
      ...(options ? { options } : {}),
    };
    out.push(def);
  }
  return out;
}

function normalizeParentSpec(raw: unknown): JavaExecParentSpec | undefined {
  if (!raw || typeof raw !== 'object') return undefined;
  const obj = raw as Record<string, unknown>;
  const kind = typeof obj.kind === 'string' ? obj.kind.trim() : '';
  if (!kind) return undefined;
  const spec: JavaExecParentSpec = { kind: kind as JavaExecParentSpec['kind'] };
  if (typeof obj.jar_id === 'string' && obj.jar_id.trim()) {
    spec.jar_id = obj.jar_id.trim();
  }
  if (Array.isArray(obj.jar_ids)) {
    const ids = obj.jar_ids
      .filter((x): x is string => typeof x === 'string' && x.trim().length > 0)
      .map((x) => x.trim());
    if (ids.length > 0) spec.jar_ids = ids;
  }
  if (typeof obj.loader_id === 'string' && obj.loader_id.trim()) {
    spec.loader_id = obj.loader_id.trim();
  }
  return spec;
}

function normalizeScriptedPlugin(raw: unknown): JavaScriptedPlugin | null {
  if (!raw || typeof raw !== 'object') return null;
  const obj = raw as Record<string, unknown>;
  const id = typeof obj.id === 'string' ? obj.id.trim() : '';
  const name = typeof obj.name === 'string' ? obj.name.trim() : '';
  const source = typeof obj.source === 'string' ? obj.source : '';
  if (!id || !name || !source.trim()) return null;
  const description = typeof obj.description === 'string' ? obj.description.trim() : '';
  const method =
    typeof obj.method === 'string' && obj.method.trim() ? obj.method.trim() : undefined;
  const parent_spec = normalizeParentSpec(obj.parent_spec);
  const target_release =
    typeof obj.target_release === 'number' &&
    Number.isFinite(obj.target_release) &&
    obj.target_release > 0
      ? Math.trunc(obj.target_release)
      : undefined;
  const created_at =
    typeof obj.created_at === 'string' && obj.created_at.trim()
      ? obj.created_at.trim()
      : new Date().toISOString();
  const updated_at =
    typeof obj.updated_at === 'string' && obj.updated_at.trim() ? obj.updated_at.trim() : undefined;
  const args_schema = normalizeScriptedPluginArgsSchema(
    Array.isArray(obj.args_schema) ? (obj.args_schema as Partial<PluginArgDefinition>[]) : []
  );
  return {
    id,
    name,
    description,
    source,
    ...(method ? { method } : {}),
    ...(parent_spec ? { parent_spec } : {}),
    ...(target_release ? { target_release } : {}),
    args_schema,
    created_at,
    ...(updated_at ? { updated_at } : {}),
  };
}

export function notifyScriptedPluginsChanged(): void {
  if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function') {
    window.dispatchEvent(new Event(SCRIPTED_PLUGINS_CHANGED_EVENT));
  }
}

export function clearLegacyScriptedPluginsStorage(storage?: StorageLike): void {
  const store = resolveStorage(storage);
  if (!store) return;
  for (const key of [SCRIPTED_PLUGINS_STORAGE_KEY, LEGACY_TYPO_SCRIPTED_PLUGINS_STORAGE_KEY]) {
    try {
      if (typeof store.removeItem === 'function') {
        store.removeItem(key);
      } else {
        store.setItem(key, '[]');
      }
    } catch {
      // ignore storage errors
    }
  }
}

export function createScriptedPluginId(name: string): string {
  const slug = name
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '_')
    .replace(/^_+|_+$/g, '')
    .slice(0, 24);
  const rand = Math.random().toString(36).slice(2, 8);
  return `script_${slug || 'plugin'}_${rand}`;
}

export function loadScriptedPlugins(storage?: StorageLike): JavaScriptedPlugin[] {
  const store = resolveStorage(storage);
  if (!store) return [];
  try {
    const raw = store.getItem(SCRIPTED_PLUGINS_STORAGE_KEY);
    if (!raw) return [];
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const out: JavaScriptedPlugin[] = [];
    const seen = new Set<string>();
    for (const item of parsed) {
      const norm = normalizeScriptedPlugin(item);
      if (!norm || seen.has(norm.id)) continue;
      seen.add(norm.id);
      out.push(norm);
    }
    return out;
  } catch {
    return [];
  }
}

export function saveScriptedPlugins(
  plugins: readonly JavaScriptedPlugin[],
  storage?: StorageLike
): void {
  const store = resolveStorage(storage);
  if (!store) return;
  try {
    store.setItem(SCRIPTED_PLUGINS_STORAGE_KEY, JSON.stringify(plugins));
    if (!storage) {
      notifyScriptedPluginsChanged();
    }
  } catch {
    // ignore quota errors
  }
}

export function upsertScriptedPlugin(
  input: Omit<JavaScriptedPlugin, 'id' | 'created_at'> & { id?: string; created_at?: string },
  storage?: StorageLike
): JavaScriptedPlugin {
  const existing = loadScriptedPlugins(storage);
  const id = input.id?.trim() || createScriptedPluginId(input.name);
  const prev = existing.find((item) => item.id === id);
  const record: JavaScriptedPlugin = {
    id,
    name: input.name.trim(),
    description: input.description.trim(),
    source: input.source,
    ...(input.method?.trim() ? { method: input.method.trim() } : {}),
    args_schema: normalizeScriptedPluginArgsSchema(input.args_schema),
    created_at: input.created_at?.trim() || prev?.created_at || new Date().toISOString(),
  };
  const next = prev
    ? existing.map((item) => (item.id === id ? record : item))
    : [record, ...existing];
  saveScriptedPlugins(next, storage);
  return record;
}

export function deleteScriptedPlugin(id: string, storage?: StorageLike): JavaScriptedPlugin[] {
  const existing = loadScriptedPlugins(storage);
  const next = existing.filter((item) => item.id !== id);
  saveScriptedPlugins(next, storage);
  return next;
}

export function exportScriptedPluginsJson(plugins: readonly JavaScriptedPlugin[]): string {
  return JSON.stringify(
    {
      schema_version: 1,
      kind: 'noone.java_scripted_plugins',
      plugins,
    },
    null,
    2
  );
}

export function parseScriptedPluginsImportJson(rawJson: string): {
  plugins: JavaScriptedPlugin[];
  error?: string;
} {
  let parsed: unknown;
  try {
    parsed = JSON.parse(rawJson);
  } catch {
    return { plugins: [], error: 'invalid_json' };
  }

  let list: unknown[] | null = null;
  if (Array.isArray(parsed)) {
    list = parsed;
  } else if (
    parsed &&
    typeof parsed === 'object' &&
    Array.isArray((parsed as Record<string, unknown>).plugins)
  ) {
    list = (parsed as Record<string, unknown>).plugins as unknown[];
  }
  if (!list) {
    return { plugins: [], error: 'invalid_format' };
  }

  const byId = new Map<string, JavaScriptedPlugin>();
  for (const rawItem of list) {
    const norm = normalizeScriptedPlugin(rawItem);
    if (!norm) continue;
    byId.set(norm.id, norm);
  }

  if (byId.size === 0) {
    return { plugins: [], error: 'no_valid_plugins' };
  }

  return {
    plugins: Array.from(byId.values()),
  };
}

export function importScriptedPluginsJson(
  rawJson: string,
  existing: readonly JavaScriptedPlugin[] = []
): { plugins: JavaScriptedPlugin[]; importedCount: number; error?: string } {
  let parsed: unknown;
  try {
    parsed = JSON.parse(rawJson);
  } catch {
    return { plugins: [...existing], importedCount: 0, error: 'invalid_json' };
  }

  let list: unknown[] | null = null;
  if (Array.isArray(parsed)) {
    list = parsed;
  } else if (
    parsed &&
    typeof parsed === 'object' &&
    Array.isArray((parsed as Record<string, unknown>).plugins)
  ) {
    list = (parsed as Record<string, unknown>).plugins as unknown[];
  }
  if (!list) {
    return { plugins: [...existing], importedCount: 0, error: 'invalid_format' };
  }

  const byId = new Map<string, JavaScriptedPlugin>();
  for (const item of existing) {
    byId.set(item.id, item);
  }

  let importedCount = 0;
  for (const rawItem of list) {
    const norm = normalizeScriptedPlugin(rawItem);
    if (!norm) continue;
    byId.set(norm.id, norm);
    importedCount++;
  }

  if (importedCount === 0) {
    return { plugins: [...existing], importedCount: 0, error: 'no_valid_plugins' };
  }

  return {
    plugins: Array.from(byId.values()),
    importedCount,
  };
}

export function getRecipeById(id: string): JavaExecRecipe | undefined {
  return JAVA_EXEC_RECIPES.find((r) => r.id === id);
}

export function formatRecipeDefaultParams(params?: Record<string, string>): string {
  if (!params) return '';
  return Object.entries(params)
    .map(([k, v]) => `${k}=${v}`)
    .join('\n');
}

function escapeJavaString(val: string): string {
  return val.replace(/\\/g, '\\\\').replace(/"/g, '\\"');
}

function javaClassLiteralForType(typeName: string): string {
  const t = typeName.trim();
  switch (t) {
    case 'boolean':
      return 'boolean.class';
    case 'byte':
      return 'byte.class';
    case 'char':
      return 'char.class';
    case 'short':
      return 'short.class';
    case 'int':
      return 'int.class';
    case 'long':
      return 'long.class';
    case 'float':
      return 'float.class';
    case 'double':
      return 'double.class';
    default:
      return `Class.forName("${escapeJavaString(t)}", false, cl)`;
  }
}

export function buildReflectionCallTemplate(opts: {
  className: string;
  methodName?: string;
  params?: readonly string[];
  modifiers?: string;
  returnType?: string;
  objectPath?: string;
  rootKind?: string;
  loaderId?: string;
  objectHandle?: string;
}): string {
  const fqcn = opts.className.trim();
  const safeClass = escapeJavaString(fqcn || 'java.lang.Object');
  const handle = opts.objectHandle?.trim() || '';
  const objectPath = opts.objectPath?.trim() || '';
  const hasObjectContext = handle.length > 0 || objectPath.length > 0;
  const lines: string[] = ['import java.lang.reflect.Method;', ''];

  if (opts.loaderId && opts.loaderId.trim()) {
    lines.push(`// Target ClassLoader: ${opts.loaderId.trim()}`);
  }
  if (handle) {
    lines.push(`// Live Object Handle: ${handle} (bound automatically to static Object target)`);
  }
  if (objectPath) {
    lines.push(`// Inspected Object Path (${opts.rootKind || 'root'}): ${objectPath}`);
  }

  if (hasObjectContext) {
    lines.push(`// Target Class: ${safeClass}`);
    lines.push('Object instance = target;');
    lines.push('if (instance == null) {');
    lines.push(
      `    throw new IllegalStateException("Live object handle (${escapeJavaString(handle || 'unbound')}) expired or unavailable for path ${escapeJavaString(objectPath || safeClass)}; re-search in Java Inspector to refresh.");`
    );
    lines.push('}');
    lines.push('Class<?> cls = instance.getClass();');
    lines.push(
      'ClassLoader cl = cls.getClassLoader() != null ? cls.getClassLoader() : Thread.currentThread().getContextClassLoader();'
    );
    if (opts.methodName && opts.methodName.trim()) {
      const methodName = escapeJavaString(opts.methodName.trim());
      const paramTypes = (opts.params ?? []).filter((p) => p.trim().length > 0);
      lines.push('Method m = null;');
      lines.push('for (Class<?> cur = cls; cur != null && m == null; cur = cur.getSuperclass()) {');
      if (paramTypes.length === 0) {
        lines.push(
          `    try { m = cur.getDeclaredMethod("${methodName}"); } catch (NoSuchMethodException ignored) {}`
        );
      } else {
        const typeExprs = paramTypes.map((p) => javaClassLiteralForType(p)).join(', ');
        lines.push(
          `    try { m = cur.getDeclaredMethod("${methodName}", ${typeExprs}); } catch (NoSuchMethodException ignored) {}`
        );
      }
      lines.push('}');
      if (paramTypes.length === 0) {
        lines.push(`if (m == null) { m = cls.getMethod("${methodName}"); }`);
      } else {
        const typeExprs = paramTypes.map((p) => javaClassLiteralForType(p)).join(', ');
        lines.push(`if (m == null) { m = cls.getMethod("${methodName}", ${typeExprs}); }`);
      }
      lines.push('m.setAccessible(true);');
      if (paramTypes.length === 0) {
        lines.push('Object res = m.invoke(instance);');
      } else {
        const argPlaceholders = paramTypes.map(() => 'null').join(', ');
        lines.push(`Object res = m.invoke(instance, new Object[] { ${argPlaceholders} });`);
      }
      lines.push('return String.valueOf(res);');
    } else {
      lines.push('StringBuilder sb = new StringBuilder();');
      lines.push('sb.append("Handle: ").append(objectHandle).append("\\n");');
      lines.push('sb.append("Class: ").append(cls.getName()).append("\\n");');
      lines.push(
        'sb.append("IdentityHash: ").append(Integer.toHexString(System.identityHashCode(instance))).append("\\n");'
      );
      lines.push('sb.append("ClassLoader: ").append(cl).append("\\n");');
      lines.push('Method[] methods = cls.getDeclaredMethods();');
      lines.push('sb.append("DeclaredMethods: ").append(methods.length).append("\\n");');
      lines.push('for (int i = 0; i < Math.min(methods.length, 20); i++) {');
      lines.push('    sb.append("  ").append(methods[i].toString()).append("\\n");');
      lines.push('}');
      lines.push('return sb.toString();');
    }
    return lines.join('\n');
  }

  lines.push('ClassLoader cl = Thread.currentThread().getContextClassLoader();');
  lines.push(`Class<?> cls = Class.forName("${safeClass}", false, cl);`);

  if (opts.methodName && opts.methodName.trim()) {
    const methodName = escapeJavaString(opts.methodName.trim());
    const paramTypes = (opts.params ?? []).filter((p) => p.trim().length > 0);
    const isStatic = (opts.modifiers ?? '').split(/\s+/).includes('static');
    if (paramTypes.length === 0) {
      lines.push(`Method m = cls.getDeclaredMethod("${methodName}");`);
    } else {
      const typeExprs = paramTypes.map((p) => javaClassLiteralForType(p)).join(', ');
      lines.push(`Method m = cls.getDeclaredMethod("${methodName}", ${typeExprs});`);
    }
    lines.push('m.setAccessible(true);');
    if (isStatic) {
      if (paramTypes.length === 0) {
        lines.push('Object res = m.invoke(null);');
      } else {
        const argPlaceholders = paramTypes.map(() => 'null').join(', ');
        lines.push(`Object res = m.invoke(null, new Object[] { ${argPlaceholders} });`);
      }
    } else {
      lines.push('Object target = cls.getDeclaredConstructor().newInstance();');
      if (paramTypes.length === 0) {
        lines.push('Object res = m.invoke(target);');
      } else {
        const argPlaceholders = paramTypes.map(() => 'null').join(', ');
        lines.push(`Object res = m.invoke(target, new Object[] { ${argPlaceholders} });`);
      }
    }
    lines.push('return String.valueOf(res);');
  } else {
    lines.push('StringBuilder sb = new StringBuilder();');
    lines.push('sb.append("Class: ").append(cls.getName()).append("\\n");');
    lines.push('sb.append("ClassLoader: ").append(cls.getClassLoader()).append("\\n");');
    lines.push('Method[] methods = cls.getDeclaredMethods();');
    lines.push('sb.append("DeclaredMethods: ").append(methods.length).append("\\n");');
    lines.push('for (int i = 0; i < Math.min(methods.length, 20); i++) {');
    lines.push('    sb.append("  ").append(methods[i].toString()).append("\\n");');
    lines.push('}');
    lines.push('return sb.toString();');
  }

  return lines.join('\n');
}
