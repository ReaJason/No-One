<%@ page trimDirectiveWhitespaces="true" contentType="application/json; charset=UTF-8" %><%
String svc = System.getenv("SERVICE_NAME");
if (svc == null) svc = "lab-tomcat10";
out.print("{\"service\":\"" + svc + "\",\"business_ok\":true,\"method\":\"" + request.getMethod() + "\"}");
%>
