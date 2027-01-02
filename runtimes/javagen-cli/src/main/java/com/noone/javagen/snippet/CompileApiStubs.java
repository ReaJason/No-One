package com.noone.javagen.snippet;

import org.objectweb.asm.ClassWriter;
import org.objectweb.asm.MethodVisitor;
import org.objectweb.asm.Opcodes;

import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

public final class CompileApiStubs {

    private static final int INTERFACE_ACCESS = Opcodes.ACC_PUBLIC | Opcodes.ACC_ABSTRACT | Opcodes.ACC_INTERFACE;
    private static final int ABSTRACT_METHOD = Opcodes.ACC_PUBLIC | Opcodes.ACC_ABSTRACT;
    private static final int PUBLIC_CLASS = Opcodes.ACC_PUBLIC | Opcodes.ACC_SUPER;
    private static final int PUBLIC_ABSTRACT_CLASS = Opcodes.ACC_PUBLIC | Opcodes.ACC_ABSTRACT | Opcodes.ACC_SUPER;
    private static final int PUBLIC_STATIC_FINAL = Opcodes.ACC_PUBLIC | Opcodes.ACC_STATIC | Opcodes.ACC_FINAL;
    private static final int CLASS_VERSION = Opcodes.V1_5;

    private static final Map<String, byte[]> JAVAX_STUBS = Collections.unmodifiableMap(buildStubs(false));
    private static final Map<String, byte[]> JAKARTA_STUBS = Collections.unmodifiableMap(buildStubs(true));

    private CompileApiStubs() {
    }

    public static byte[] findStub(String binaryName) {
        return findStub(binaryName, false);
    }

    public static byte[] findStub(String binaryName, boolean jakarta) {
        if (binaryName == null || binaryName.isEmpty()) {
            return null;
        }
        String normalized = normalizeBinaryName(binaryName);
        return (jakarta ? JAKARTA_STUBS : JAVAX_STUBS).get(normalized);
    }

    public static boolean containsStub(String binaryName) {
        return findStub(binaryName, false) != null;
    }

    public static List<String> listStubNames(String packageName, boolean recurse) {
        return listStubNames(packageName, recurse, false);
    }

    public static List<String> listStubNames(String packageName, boolean recurse, boolean jakarta) {
        String pkg = packageName == null ? "" : packageName.replace('/', '.').trim();
        while (pkg.startsWith(".")) {
            pkg = pkg.substring(1);
        }
        while (pkg.endsWith(".")) {
            pkg = pkg.substring(0, pkg.length() - 1);
        }
        List<String> out = new ArrayList<>();
        for (String fqcn : (jakarta ? JAKARTA_STUBS : JAVAX_STUBS).keySet()) {
            int dot = fqcn.lastIndexOf('.');
            String clsPkg = dot >= 0 ? fqcn.substring(0, dot) : "";
            if (pkg.isEmpty()) {
                if (recurse || clsPkg.isEmpty()) {
                    out.add(fqcn);
                }
            } else if (clsPkg.equals(pkg)) {
                out.add(fqcn);
            } else if (recurse && clsPkg.startsWith(pkg + ".")) {
                out.add(fqcn);
            }
        }
        return out;
    }

    private static String normalizeBinaryName(String raw) {
        String s = raw.replace('/', '.');
        if (s.endsWith(".class")) {
            s = s.substring(0, s.length() - 6);
        }
        return s;
    }

    private static Map<String, byte[]> buildStubs(boolean jakarta) {
        Map<String, byte[]> out = new LinkedHashMap<>();
        registerServletFamily(out, "javax/servlet");
        registerServletFamily(out, "jakarta/servlet");
        registerSpringFamily(out, jakarta);
        return out;
    }

    private static void put(Map<String, byte[]> out, String internalName, byte[] bytecode) {
        out.put(internalName.replace('/', '.'), bytecode);
    }

    private static void registerServletFamily(Map<String, byte[]> out, String base) {
        String servletException = base + "/ServletException";
        String requestDispatcher = base + "/RequestDispatcher";
        String servletInputStream = base + "/ServletInputStream";
        String servletOutputStream = base + "/ServletOutputStream";
        String servlet = base + "/Servlet";
        String servletContext = base + "/ServletContext";
        String servletRequest = base + "/ServletRequest";
        String servletResponse = base + "/ServletResponse";
        String filter = base + "/Filter";
        String filterChain = base + "/FilterChain";
        String filterConfig = base + "/FilterConfig";
        String servletConfig = base + "/ServletConfig";
        String cookie = base + "/http/Cookie";
        String httpSession = base + "/http/HttpSession";
        String httpServletRequest = base + "/http/HttpServletRequest";
        String httpServletResponse = base + "/http/HttpServletResponse";

        put(out, servletException, buildExceptionClass(servletException, "java/lang/Exception"));
        put(out, requestDispatcher, buildRequestDispatcher(requestDispatcher, servletRequest, servletResponse, servletException));
        put(out, servletInputStream, buildServletInputStream(servletInputStream));
        put(out, servletOutputStream, buildServletOutputStream(servletOutputStream));
        put(out, servlet, buildServlet(servlet, servletConfig, servletRequest, servletResponse, servletException));
        put(out, servletContext, buildServletContext(servletContext, requestDispatcher));
        put(out, servletRequest, buildServletRequest(servletRequest, servletInputStream, requestDispatcher, servletContext));
        put(out, servletResponse, buildServletResponse(servletResponse, servletOutputStream));
        put(out, filter, buildFilter(filter, filterConfig, servletRequest, servletResponse, filterChain, servletException));
        put(out, filterChain, buildFilterChain(filterChain, servletRequest, servletResponse, servletException));
        put(out, filterConfig, buildFilterConfig(filterConfig, servletContext));
        put(out, servletConfig, buildServletConfig(servletConfig, servletContext));
        put(out, cookie, buildCookie(cookie));
        put(out, httpSession, buildHttpSession(httpSession, servletContext));
        put(out, httpServletRequest, buildHttpServletRequest(httpServletRequest, servletRequest, cookie, httpSession));
        put(out, httpServletResponse, buildHttpServletResponse(httpServletResponse, servletResponse, cookie));
    }

    private static void registerSpringFamily(Map<String, byte[]> out, boolean jakarta) {
        String beansException = "org/springframework/beans/BeansException";
        String beanFactory = "org/springframework/beans/factory/BeanFactory";
        String listableBeanFactory = "org/springframework/beans/factory/ListableBeanFactory";
        String hierarchicalBeanFactory = "org/springframework/beans/factory/HierarchicalBeanFactory";
        String propertyResolver = "org/springframework/core/env/PropertyResolver";
        String propertySource = "org/springframework/core/env/PropertySource";
        String enumerablePropertySource = "org/springframework/core/env/EnumerablePropertySource";
        String propertySources = "org/springframework/core/env/PropertySources";
        String mutablePropertySources = "org/springframework/core/env/MutablePropertySources";
        String environment = "org/springframework/core/env/Environment";
        String configurableEnvironment = "org/springframework/core/env/ConfigurableEnvironment";
        String environmentCapable = "org/springframework/core/env/EnvironmentCapable";
        String applicationContext = "org/springframework/context/ApplicationContext";
        String webApplicationContext = "org/springframework/web/context/WebApplicationContext";
        String servletContext = jakarta ? "jakarta/servlet/ServletContext" : "javax/servlet/ServletContext";

        put(out, beansException, buildExceptionClass(beansException, "java/lang/RuntimeException"));
        put(out, beanFactory, buildBeanFactory(beanFactory, beansException));
        put(out, listableBeanFactory, buildListableBeanFactory(listableBeanFactory, beanFactory, beansException));
        put(out, hierarchicalBeanFactory, buildHierarchicalBeanFactory(hierarchicalBeanFactory, beanFactory));
        put(out, propertyResolver, buildPropertyResolver(propertyResolver));
        put(out, propertySource, buildPropertySource(propertySource));
        put(out, enumerablePropertySource, buildEnumerablePropertySource(enumerablePropertySource, propertySource));
        put(out, propertySources, buildPropertySources(propertySources, propertySource));
        put(out, mutablePropertySources, buildMutablePropertySources(mutablePropertySources, propertySources, propertySource));
        put(out, environment, buildEnvironment(environment, propertyResolver));
        put(out, configurableEnvironment, buildConfigurableEnvironment(configurableEnvironment, environment, mutablePropertySources));
        put(out, environmentCapable, buildEnvironmentCapable(environmentCapable, environment));
        put(out, applicationContext, buildApplicationContext(applicationContext, environmentCapable, listableBeanFactory, hierarchicalBeanFactory, environment));
        put(out, webApplicationContext, buildWebApplicationContext(webApplicationContext, applicationContext, servletContext));
    }

    private static byte[] buildExceptionClass(String name, String superName) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, PUBLIC_CLASS, name, null, superName, null);
        emitSuperCtor(cw, superName, "()V", 1);
        emitSuperCtor1(cw, superName, "(Ljava/lang/String;)V");
        emitSuperCtor1(cw, superName, "(Ljava/lang/Throwable;)V");
        emitSuperCtor2(cw, superName, "(Ljava/lang/String;Ljava/lang/Throwable;)V");
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildRequestDispatcher(String name, String req, String resp, String ex) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", null);
        String desc = "(L" + req + ";L" + resp + ";)V";
        String[] exs = new String[]{ex, "java/io/IOException"};
        cw.visitMethod(ABSTRACT_METHOD, "forward", desc, null, exs).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "include", desc, null, exs).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildServletInputStream(String name) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, PUBLIC_ABSTRACT_CLASS, name, null, "java/io/InputStream", null);
        emitSuperCtor(cw, "java/io/InputStream", "()V", 1);
        emitStubMethodInt(cw, "readLine", "([BII)I", new String[]{"java/io/IOException"});
        cw.visitMethod(ABSTRACT_METHOD, "isFinished", "()Z", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "isReady", "()Z", null, null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildServletOutputStream(String name) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, PUBLIC_ABSTRACT_CLASS, name, null, "java/io/OutputStream", null);
        emitSuperCtor(cw, "java/io/OutputStream", "()V", 1);
        String[] io = new String[]{"java/io/IOException"};
        emitStubMethodVoid(cw, "print", "(Ljava/lang/String;)V", io);
        emitStubMethodVoid(cw, "println", "()V", io);
        emitStubMethodVoid(cw, "println", "(Ljava/lang/String;)V", io);
        cw.visitMethod(ABSTRACT_METHOD, "isReady", "()Z", null, null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildServlet(String name, String config, String req, String resp, String ex) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", null);
        cw.visitMethod(ABSTRACT_METHOD, "init", "(L" + config + ";)V", null, new String[]{ex}).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getServletConfig", "()L" + config + ";", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "service", "(L" + req + ";L" + resp + ";)V", null, new String[]{ex, "java/io/IOException"}).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getServletInfo", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "destroy", "()V", null, null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildServletContext(String name, String dispatcher) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", null);
        cw.visitMethod(ABSTRACT_METHOD, "getContextPath", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getMajorVersion", "()I", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getMinorVersion", "()I", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getMimeType", "(Ljava/lang/String;)Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getResourcePaths", "(Ljava/lang/String;)Ljava/util/Set;", "(Ljava/lang/String;)Ljava/util/Set<Ljava/lang/String;>;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getResource", "(Ljava/lang/String;)Ljava/net/URL;", null, new String[]{"java/net/MalformedURLException"}).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getResourceAsStream", "(Ljava/lang/String;)Ljava/io/InputStream;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getRequestDispatcher", "(Ljava/lang/String;)L" + dispatcher + ";", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getRealPath", "(Ljava/lang/String;)Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getServerInfo", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getInitParameter", "(Ljava/lang/String;)Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getInitParameterNames", "()Ljava/util/Enumeration;", "()Ljava/util/Enumeration<Ljava/lang/String;>;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getAttribute", "(Ljava/lang/String;)Ljava/lang/Object;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getAttributeNames", "()Ljava/util/Enumeration;", "()Ljava/util/Enumeration<Ljava/lang/String;>;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "setAttribute", "(Ljava/lang/String;Ljava/lang/Object;)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "removeAttribute", "(Ljava/lang/String;)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getServletContextName", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getClassLoader", "()Ljava/lang/ClassLoader;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getFilterRegistrations", "()Ljava/util/Map;", "()Ljava/util/Map<Ljava/lang/String;Ljava/lang/Object;>;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getServletRegistrations", "()Ljava/util/Map;", "()Ljava/util/Map<Ljava/lang/String;Ljava/lang/Object;>;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "log", "(Ljava/lang/String;)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "log", "(Ljava/lang/String;Ljava/lang/Throwable;)V", null, null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildServletRequest(String name, String inputStream, String dispatcher, String context) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", null);
        cw.visitMethod(ABSTRACT_METHOD, "getAttribute", "(Ljava/lang/String;)Ljava/lang/Object;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getAttributeNames", "()Ljava/util/Enumeration;", "()Ljava/util/Enumeration<Ljava/lang/String;>;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getCharacterEncoding", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "setCharacterEncoding", "(Ljava/lang/String;)V", null, new String[]{"java/io/UnsupportedEncodingException"}).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getContentLength", "()I", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getContentLengthLong", "()J", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getContentType", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getInputStream", "()L" + inputStream + ";", null, new String[]{"java/io/IOException"}).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getParameter", "(Ljava/lang/String;)Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getParameterNames", "()Ljava/util/Enumeration;", "()Ljava/util/Enumeration<Ljava/lang/String;>;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getParameterValues", "(Ljava/lang/String;)[Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getParameterMap", "()Ljava/util/Map;", "()Ljava/util/Map<Ljava/lang/String;[Ljava/lang/String;>;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getProtocol", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getScheme", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getServerName", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getServerPort", "()I", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getReader", "()Ljava/io/BufferedReader;", null, new String[]{"java/io/IOException"}).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getRemoteAddr", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getRemoteHost", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getRemotePort", "()I", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "setAttribute", "(Ljava/lang/String;Ljava/lang/Object;)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "removeAttribute", "(Ljava/lang/String;)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getLocale", "()Ljava/util/Locale;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "isSecure", "()Z", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getRequestDispatcher", "(Ljava/lang/String;)L" + dispatcher + ";", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getLocalName", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getLocalAddr", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getLocalPort", "()I", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getServletContext", "()L" + context + ";", null, null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildServletResponse(String name, String outputStream) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", null);
        String[] io = new String[]{"java/io/IOException"};
        cw.visitMethod(ABSTRACT_METHOD, "getCharacterEncoding", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getContentType", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getOutputStream", "()L" + outputStream + ";", null, io).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getWriter", "()Ljava/io/PrintWriter;", null, io).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "setCharacterEncoding", "(Ljava/lang/String;)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "setContentLength", "(I)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "setContentLengthLong", "(J)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "setContentType", "(Ljava/lang/String;)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "setBufferSize", "(I)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getBufferSize", "()I", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "flushBuffer", "()V", null, io).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "resetBuffer", "()V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "isCommitted", "()Z", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "reset", "()V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "setLocale", "(Ljava/util/Locale;)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getLocale", "()Ljava/util/Locale;", null, null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildFilter(String name, String filterConfig, String req, String resp, String chain, String ex) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", null);
        cw.visitMethod(ABSTRACT_METHOD, "init", "(L" + filterConfig + ";)V", null, new String[]{ex}).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "doFilter", "(L" + req + ";L" + resp + ";L" + chain + ";)V", null, new String[]{"java/io/IOException", ex}).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "destroy", "()V", null, null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildFilterChain(String name, String req, String resp, String ex) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", null);
        cw.visitMethod(ABSTRACT_METHOD, "doFilter", "(L" + req + ";L" + resp + ";)V", null, new String[]{"java/io/IOException", ex}).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildFilterConfig(String name, String context) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", null);
        cw.visitMethod(ABSTRACT_METHOD, "getFilterName", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getServletContext", "()L" + context + ";", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getInitParameter", "(Ljava/lang/String;)Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getInitParameterNames", "()Ljava/util/Enumeration;", "()Ljava/util/Enumeration<Ljava/lang/String;>;", null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildServletConfig(String name, String context) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", null);
        cw.visitMethod(ABSTRACT_METHOD, "getServletName", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getServletContext", "()L" + context + ";", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getInitParameter", "(Ljava/lang/String;)Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getInitParameterNames", "()Ljava/util/Enumeration;", "()Ljava/util/Enumeration<Ljava/lang/String;>;", null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildCookie(String name) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, PUBLIC_CLASS, name, null, "java/lang/Object", new String[]{"java/io/Serializable", "java/lang/Cloneable"});
        MethodVisitor mv = cw.visitMethod(Opcodes.ACC_PUBLIC, "<init>", "(Ljava/lang/String;Ljava/lang/String;)V", null, null);
        mv.visitCode();
        mv.visitVarInsn(Opcodes.ALOAD, 0);
        mv.visitMethodInsn(Opcodes.INVOKESPECIAL, "java/lang/Object", "<init>", "()V", false);
        mv.visitInsn(Opcodes.RETURN);
        mv.visitMaxs(1, 3);
        mv.visitEnd();
        emitStubMethodObject(cw, "getName", "()Ljava/lang/String;");
        emitStubMethodObject(cw, "getValue", "()Ljava/lang/String;");
        emitStubMethodVoid(cw, "setValue", "(Ljava/lang/String;)V", null);
        emitStubMethodObject(cw, "getPath", "()Ljava/lang/String;");
        emitStubMethodVoid(cw, "setPath", "(Ljava/lang/String;)V", null);
        emitStubMethodObject(cw, "getDomain", "()Ljava/lang/String;");
        emitStubMethodVoid(cw, "setDomain", "(Ljava/lang/String;)V", null);
        emitStubMethodInt(cw, "getMaxAge", "()I", null);
        emitStubMethodVoid(cw, "setMaxAge", "(I)V", null);
        emitStubMethodInt(cw, "getSecure", "()Z", null);
        emitStubMethodVoid(cw, "setSecure", "(Z)V", null);
        emitStubMethodInt(cw, "isHttpOnly", "()Z", null);
        emitStubMethodVoid(cw, "setHttpOnly", "(Z)V", null);
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildHttpSession(String name, String context) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", null);
        cw.visitMethod(ABSTRACT_METHOD, "getCreationTime", "()J", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getId", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getLastAccessedTime", "()J", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getServletContext", "()L" + context + ";", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "setMaxInactiveInterval", "(I)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getMaxInactiveInterval", "()I", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getAttribute", "(Ljava/lang/String;)Ljava/lang/Object;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getAttributeNames", "()Ljava/util/Enumeration;", "()Ljava/util/Enumeration<Ljava/lang/String;>;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "setAttribute", "(Ljava/lang/String;Ljava/lang/Object;)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "removeAttribute", "(Ljava/lang/String;)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "invalidate", "()V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "isNew", "()Z", null, null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildHttpServletRequest(String name, String servletRequest, String cookie, String session) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", new String[]{servletRequest});
        cw.visitMethod(ABSTRACT_METHOD, "getAuthType", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getCookies", "()[L" + cookie + ";", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getDateHeader", "(Ljava/lang/String;)J", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getHeader", "(Ljava/lang/String;)Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getHeaders", "(Ljava/lang/String;)Ljava/util/Enumeration;", "(Ljava/lang/String;)Ljava/util/Enumeration<Ljava/lang/String;>;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getHeaderNames", "()Ljava/util/Enumeration;", "()Ljava/util/Enumeration<Ljava/lang/String;>;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getIntHeader", "(Ljava/lang/String;)I", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getMethod", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getPathInfo", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getPathTranslated", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getContextPath", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getQueryString", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getRemoteUser", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "isUserInRole", "(Ljava/lang/String;)Z", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getUserPrincipal", "()Ljava/security/Principal;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getRequestedSessionId", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getRequestURI", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getRequestURL", "()Ljava/lang/StringBuffer;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getServletPath", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getSession", "(Z)L" + session + ";", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getSession", "()L" + session + ";", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "isRequestedSessionIdValid", "()Z", null, null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildHttpServletResponse(String name, String servletResponse, String cookie) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", new String[]{servletResponse});
        cw.visitField(PUBLIC_STATIC_FINAL, "SC_OK", "I", null, Integer.valueOf(200)).visitEnd();
        cw.visitField(PUBLIC_STATIC_FINAL, "SC_MOVED_TEMPORARILY", "I", null, Integer.valueOf(302)).visitEnd();
        cw.visitField(PUBLIC_STATIC_FINAL, "SC_BAD_REQUEST", "I", null, Integer.valueOf(400)).visitEnd();
        cw.visitField(PUBLIC_STATIC_FINAL, "SC_UNAUTHORIZED", "I", null, Integer.valueOf(401)).visitEnd();
        cw.visitField(PUBLIC_STATIC_FINAL, "SC_FORBIDDEN", "I", null, Integer.valueOf(403)).visitEnd();
        cw.visitField(PUBLIC_STATIC_FINAL, "SC_NOT_FOUND", "I", null, Integer.valueOf(404)).visitEnd();
        cw.visitField(PUBLIC_STATIC_FINAL, "SC_INTERNAL_SERVER_ERROR", "I", null, Integer.valueOf(500)).visitEnd();
        String[] io = new String[]{"java/io/IOException"};
        cw.visitMethod(ABSTRACT_METHOD, "addCookie", "(L" + cookie + ";)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "containsHeader", "(Ljava/lang/String;)Z", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "encodeURL", "(Ljava/lang/String;)Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "encodeRedirectURL", "(Ljava/lang/String;)Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "sendError", "(ILjava/lang/String;)V", null, io).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "sendError", "(I)V", null, io).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "sendRedirect", "(Ljava/lang/String;)V", null, io).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "setDateHeader", "(Ljava/lang/String;J)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "addDateHeader", "(Ljava/lang/String;J)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "setHeader", "(Ljava/lang/String;Ljava/lang/String;)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "addHeader", "(Ljava/lang/String;Ljava/lang/String;)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "setIntHeader", "(Ljava/lang/String;I)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "addIntHeader", "(Ljava/lang/String;I)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "setStatus", "(I)V", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getStatus", "()I", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getHeader", "(Ljava/lang/String;)Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getHeaders", "(Ljava/lang/String;)Ljava/util/Collection;", "(Ljava/lang/String;)Ljava/util/Collection<Ljava/lang/String;>;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getHeaderNames", "()Ljava/util/Collection;", "()Ljava/util/Collection<Ljava/lang/String;>;", null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildBeanFactory(String name, String beansException) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", null);
        String[] exs = new String[]{beansException};
        cw.visitMethod(ABSTRACT_METHOD, "getBean", "(Ljava/lang/String;)Ljava/lang/Object;", null, exs).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getBean", "(Ljava/lang/String;Ljava/lang/Class;)Ljava/lang/Object;", "<T:Ljava/lang/Object;>(Ljava/lang/String;Ljava/lang/Class<TT;>;)TT;", exs).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD | Opcodes.ACC_VARARGS, "getBean", "(Ljava/lang/String;[Ljava/lang/Object;)Ljava/lang/Object;", null, exs).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getBean", "(Ljava/lang/Class;)Ljava/lang/Object;", "<T:Ljava/lang/Object;>(Ljava/lang/Class<TT;>;)TT;", exs).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD | Opcodes.ACC_VARARGS, "getBean", "(Ljava/lang/Class;[Ljava/lang/Object;)Ljava/lang/Object;", "<T:Ljava/lang/Object;>(Ljava/lang/Class<TT;>;[Ljava/lang/Object;)TT;", exs).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "containsBean", "(Ljava/lang/String;)Z", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "isSingleton", "(Ljava/lang/String;)Z", null, exs).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "isPrototype", "(Ljava/lang/String;)Z", null, exs).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getType", "(Ljava/lang/String;)Ljava/lang/Class;", "(Ljava/lang/String;)Ljava/lang/Class<*>;", exs).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getAliases", "(Ljava/lang/String;)[Ljava/lang/String;", null, null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildListableBeanFactory(String name, String beanFactory, String beansException) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", new String[]{beanFactory});
        String[] exs = new String[]{beansException};
        cw.visitMethod(ABSTRACT_METHOD, "containsBeanDefinition", "(Ljava/lang/String;)Z", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getBeanDefinitionCount", "()I", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getBeanDefinitionNames", "()[Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getBeanNamesForType", "(Ljava/lang/Class;)[Ljava/lang/String;", "(Ljava/lang/Class<*>;)[Ljava/lang/String;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getBeanNamesForType", "(Ljava/lang/Class;ZZ)[Ljava/lang/String;", "(Ljava/lang/Class<*>;ZZ)[Ljava/lang/String;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getBeansOfType", "(Ljava/lang/Class;)Ljava/util/Map;", "<T:Ljava/lang/Object;>(Ljava/lang/Class<TT;>;)Ljava/util/Map<Ljava/lang/String;TT;>;", exs).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getBeansOfType", "(Ljava/lang/Class;ZZ)Ljava/util/Map;", "<T:Ljava/lang/Object;>(Ljava/lang/Class<TT;>;ZZ)Ljava/util/Map<Ljava/lang/String;TT;>;", exs).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getBeanNamesForAnnotation", "(Ljava/lang/Class;)[Ljava/lang/String;", "(Ljava/lang/Class<+Ljava/lang/annotation/Annotation;>;)[Ljava/lang/String;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getBeansWithAnnotation", "(Ljava/lang/Class;)Ljava/util/Map;", "(Ljava/lang/Class<+Ljava/lang/annotation/Annotation;>;)Ljava/util/Map<Ljava/lang/String;Ljava/lang/Object;>;", exs).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildHierarchicalBeanFactory(String name, String beanFactory) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", new String[]{beanFactory});
        cw.visitMethod(ABSTRACT_METHOD, "getParentBeanFactory", "()L" + beanFactory + ";", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "containsLocalBean", "(Ljava/lang/String;)Z", null, null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildPropertyResolver(String name) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", null);
        cw.visitMethod(ABSTRACT_METHOD, "containsProperty", "(Ljava/lang/String;)Z", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getProperty", "(Ljava/lang/String;)Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getProperty", "(Ljava/lang/String;Ljava/lang/String;)Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getProperty", "(Ljava/lang/String;Ljava/lang/Class;)Ljava/lang/Object;", "<T:Ljava/lang/Object;>(Ljava/lang/String;Ljava/lang/Class<TT;>;)TT;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getProperty", "(Ljava/lang/String;Ljava/lang/Class;Ljava/lang/Object;)Ljava/lang/Object;", "<T:Ljava/lang/Object;>(Ljava/lang/String;Ljava/lang/Class<TT;>;TT;)TT;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getRequiredProperty", "(Ljava/lang/String;)Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getRequiredProperty", "(Ljava/lang/String;Ljava/lang/Class;)Ljava/lang/Object;", "<T:Ljava/lang/Object;>(Ljava/lang/String;Ljava/lang/Class<TT;>;)TT;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "resolvePlaceholders", "(Ljava/lang/String;)Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "resolveRequiredPlaceholders", "(Ljava/lang/String;)Ljava/lang/String;", null, null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildPropertySource(String name) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, PUBLIC_ABSTRACT_CLASS, name, "<T:Ljava/lang/Object;>Ljava/lang/Object;", "java/lang/Object", null);
        emitSuperCtor(cw, "java/lang/Object", "()V", 1);
        emitStubMethodObject(cw, "getName", "()Ljava/lang/String;");
        emitStubMethodObject(cw, "getSource", "()Ljava/lang/Object;");
        cw.visitMethod(ABSTRACT_METHOD, "getProperty", "(Ljava/lang/String;)Ljava/lang/Object;", null, null).visitEnd();
        emitStubMethodInt(cw, "containsProperty", "(Ljava/lang/String;)Z", null);
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildEnumerablePropertySource(String name, String propertySource) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, PUBLIC_ABSTRACT_CLASS, name, "<T:Ljava/lang/Object;>L" + propertySource + "<TT;>;", propertySource, null);
        emitSuperCtor(cw, propertySource, "()V", 1);
        cw.visitMethod(ABSTRACT_METHOD, "getPropertyNames", "()[Ljava/lang/String;", null, null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildPropertySources(String name, String propertySource) {
        ClassWriter cw = new ClassWriter(0);
        String sig = "Ljava/lang/Object;Ljava/lang/Iterable<L" + propertySource + "<*>;>;";
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, sig, "java/lang/Object", new String[]{"java/lang/Iterable"});
        cw.visitMethod(ABSTRACT_METHOD, "contains", "(Ljava/lang/String;)Z", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "get", "(Ljava/lang/String;)L" + propertySource + ";", "(Ljava/lang/String;)L" + propertySource + "<*>;", null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildMutablePropertySources(String name, String propertySources, String propertySource) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, PUBLIC_CLASS, name, null, "java/lang/Object", new String[]{propertySources});
        emitSuperCtor(cw, "java/lang/Object", "()V", 1);
        emitStubMethodObject(cw, "iterator", "()Ljava/util/Iterator;");
        emitStubMethodInt(cw, "contains", "(Ljava/lang/String;)Z", null);
        emitStubMethodObject(cw, "get", "(Ljava/lang/String;)L" + propertySource + ";");
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildEnvironment(String name, String propertyResolver) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", new String[]{propertyResolver});
        cw.visitMethod(ABSTRACT_METHOD, "getActiveProfiles", "()[Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getDefaultProfiles", "()[Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD | Opcodes.ACC_VARARGS, "acceptsProfiles", "([Ljava/lang/String;)Z", null, null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildConfigurableEnvironment(String name, String environment, String mutablePropertySources) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", new String[]{environment});
        cw.visitMethod(ABSTRACT_METHOD, "getPropertySources", "()L" + mutablePropertySources + ";", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getSystemProperties", "()Ljava/util/Map;", "()Ljava/util/Map<Ljava/lang/String;Ljava/lang/Object;>;", null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getSystemEnvironment", "()Ljava/util/Map;", "()Ljava/util/Map<Ljava/lang/String;Ljava/lang/Object;>;", null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildEnvironmentCapable(String name, String environment) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", null);
        cw.visitMethod(ABSTRACT_METHOD, "getEnvironment", "()L" + environment + ";", null, null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildApplicationContext(
            String name, String envCapable, String listable, String hierarchical, String environment) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object",
                new String[]{envCapable, listable, hierarchical});
        cw.visitMethod(ABSTRACT_METHOD, "getId", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getApplicationName", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getDisplayName", "()Ljava/lang/String;", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getStartupDate", "()J", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getParent", "()L" + name + ";", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getEnvironment", "()L" + environment + ";", null, null).visitEnd();
        cw.visitMethod(ABSTRACT_METHOD, "getClassLoader", "()Ljava/lang/ClassLoader;", null, null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static byte[] buildWebApplicationContext(String name, String appContext, String servletContext) {
        ClassWriter cw = new ClassWriter(0);
        cw.visit(CLASS_VERSION, INTERFACE_ACCESS, name, null, "java/lang/Object", new String[]{appContext});
        cw.visitMethod(ABSTRACT_METHOD, "getServletContext", "()L" + servletContext + ";", null, null).visitEnd();
        cw.visitEnd();
        return cw.toByteArray();
    }

    private static void emitSuperCtor(ClassWriter cw, String superName, String desc, int locals) {
        MethodVisitor mv = cw.visitMethod(Opcodes.ACC_PUBLIC, "<init>", desc, null, null);
        mv.visitCode();
        mv.visitVarInsn(Opcodes.ALOAD, 0);
        mv.visitMethodInsn(Opcodes.INVOKESPECIAL, superName, "<init>", "()V", false);
        mv.visitInsn(Opcodes.RETURN);
        mv.visitMaxs(1, locals);
        mv.visitEnd();
    }

    private static void emitSuperCtor1(ClassWriter cw, String superName, String desc) {
        MethodVisitor mv = cw.visitMethod(Opcodes.ACC_PUBLIC, "<init>", desc, null, null);
        mv.visitCode();
        mv.visitVarInsn(Opcodes.ALOAD, 0);
        mv.visitVarInsn(Opcodes.ALOAD, 1);
        mv.visitMethodInsn(Opcodes.INVOKESPECIAL, superName, "<init>", desc, false);
        mv.visitInsn(Opcodes.RETURN);
        mv.visitMaxs(2, 2);
        mv.visitEnd();
    }

    private static void emitSuperCtor2(ClassWriter cw, String superName, String desc) {
        MethodVisitor mv = cw.visitMethod(Opcodes.ACC_PUBLIC, "<init>", desc, null, null);
        mv.visitCode();
        mv.visitVarInsn(Opcodes.ALOAD, 0);
        mv.visitVarInsn(Opcodes.ALOAD, 1);
        mv.visitVarInsn(Opcodes.ALOAD, 2);
        mv.visitMethodInsn(Opcodes.INVOKESPECIAL, superName, "<init>", desc, false);
        mv.visitInsn(Opcodes.RETURN);
        mv.visitMaxs(3, 3);
        mv.visitEnd();
    }

    private static void emitStubMethodVoid(ClassWriter cw, String name, String desc, String[] exceptions) {
        MethodVisitor mv = cw.visitMethod(Opcodes.ACC_PUBLIC, name, desc, null, exceptions);
        mv.visitCode();
        mv.visitInsn(Opcodes.RETURN);
        mv.visitMaxs(0, 4);
        mv.visitEnd();
    }

    private static void emitStubMethodInt(ClassWriter cw, String name, String desc, String[] exceptions) {
        MethodVisitor mv = cw.visitMethod(Opcodes.ACC_PUBLIC, name, desc, null, exceptions);
        mv.visitCode();
        mv.visitInsn(Opcodes.ICONST_0);
        mv.visitInsn(Opcodes.IRETURN);
        mv.visitMaxs(1, 5);
        mv.visitEnd();
    }

    private static void emitStubMethodObject(ClassWriter cw, String name, String desc) {
        MethodVisitor mv = cw.visitMethod(Opcodes.ACC_PUBLIC, name, desc, null, null);
        mv.visitCode();
        mv.visitInsn(Opcodes.ACONST_NULL);
        mv.visitInsn(Opcodes.ARETURN);
        mv.visitMaxs(1, 3);
        mv.visitEnd();
    }
}
