package com.noone.javagen;

import com.reajason.javaweb.memshell.config.ShellToolConfig;

public class NoOneConnectorToolConfig extends ShellToolConfig {

    private String pskHex;
    private String trafficMode;
    private String trafficName;
    private String trafficValue;
    private String connectorBase64;
    private String connectorClassName;

    private String requestMethod = "POST";
    private String requestContentType = "";
    private String[] reqMatchRules = new String[0];
    private String requestCarrierType = "raw_body";
    private String requestFieldName = "payload";
    private String requestLeftAnchor = "";
    private String requestRightAnchor = "";
    private String requestEncoding = "raw";
    private String[] reqHeaders = new String[0];
    private String[] reqQueryParams = new String[0];
    private String[] reqCookies = new String[0];
    private String[] reqExtraFields = new String[0];
    private String reqFileName = "";
    private String reqPartContentType = "";
    private int maxEncodedBodyBytes = 5 * 1024 * 1024;

    private int respStatus = 200;
    private String respContentType = "application/octet-stream";
    private String[] respHeaders = new String[0];
    private boolean respHasCacheControl = false;
    private String respCarrierType = "raw_body";
    private String respCarrierField = "";
    private String respTemplatePrefix = "";
    private String respTemplateSuffix = "";
    private String respTemplate = "";
    private String respLeftAnchor = "";
    private String respRightAnchor = "";
    private String respFileName = "";
    private String respPartContentType = "";
    private String[] respExtraFields = new String[0];
    private String respEncoding = "raw";

    private int fallbackStatus = 200;
    private String fallbackContentType = "application/json";
    private String fallbackBody = "{\"status\":\"ok\"}";

    public NoOneConnectorToolConfig() {
        super();
    }

    public String getPskHex() { return pskHex; }
    public void setPskHex(String pskHex) { this.pskHex = pskHex; }

    public String getTrafficMode() { return trafficMode; }
    public void setTrafficMode(String trafficMode) { this.trafficMode = trafficMode; }

    public String getTrafficName() { return trafficName; }
    public void setTrafficName(String trafficName) { this.trafficName = trafficName; }

    public String getTrafficValue() { return trafficValue; }
    public void setTrafficValue(String trafficValue) { this.trafficValue = trafficValue; }

    public String getConnectorBase64() { return connectorBase64; }
    public void setConnectorBase64(String connectorBase64) { this.connectorBase64 = connectorBase64; }

    public String getConnectorClassName() { return connectorClassName; }
    public void setConnectorClassName(String connectorClassName) { this.connectorClassName = connectorClassName; }

    public String getRequestMethod() { return requestMethod; }
    public void setRequestMethod(String requestMethod) { this.requestMethod = requestMethod; }

    public String getRequestContentType() { return requestContentType; }
    public void setRequestContentType(String requestContentType) { this.requestContentType = requestContentType; }

    public String[] getReqMatchRules() { return reqMatchRules; }
    public void setReqMatchRules(String[] reqMatchRules) { this.reqMatchRules = reqMatchRules; }

    public String getRequestCarrierType() { return requestCarrierType; }
    public void setRequestCarrierType(String requestCarrierType) { this.requestCarrierType = requestCarrierType; }

    public String getRequestFieldName() { return requestFieldName; }
    public void setRequestFieldName(String requestFieldName) { this.requestFieldName = requestFieldName; }

    public String getRequestLeftAnchor() { return requestLeftAnchor; }
    public void setRequestLeftAnchor(String requestLeftAnchor) { this.requestLeftAnchor = requestLeftAnchor; }

    public String getRequestRightAnchor() { return requestRightAnchor; }
    public void setRequestRightAnchor(String requestRightAnchor) { this.requestRightAnchor = requestRightAnchor; }

    public String getRequestEncoding() { return requestEncoding; }
    public void setRequestEncoding(String requestEncoding) { this.requestEncoding = requestEncoding; }

    public String[] getReqHeaders() { return reqHeaders; }
    public void setReqHeaders(String[] reqHeaders) { this.reqHeaders = reqHeaders; }

    public String[] getReqQueryParams() { return reqQueryParams; }
    public void setReqQueryParams(String[] reqQueryParams) { this.reqQueryParams = reqQueryParams; }

    public String[] getReqCookies() { return reqCookies; }
    public void setReqCookies(String[] reqCookies) { this.reqCookies = reqCookies; }

    public String[] getReqExtraFields() { return reqExtraFields; }
    public void setReqExtraFields(String[] reqExtraFields) { this.reqExtraFields = reqExtraFields; }

    public String getReqFileName() { return reqFileName; }
    public void setReqFileName(String reqFileName) { this.reqFileName = reqFileName; }

    public String getReqPartContentType() { return reqPartContentType; }
    public void setReqPartContentType(String reqPartContentType) { this.reqPartContentType = reqPartContentType; }

    public int getMaxEncodedBodyBytes() { return maxEncodedBodyBytes; }
    public void setMaxEncodedBodyBytes(int maxEncodedBodyBytes) { this.maxEncodedBodyBytes = maxEncodedBodyBytes; }

    public int getRespStatus() { return respStatus; }
    public void setRespStatus(int respStatus) { this.respStatus = respStatus; }

    public String getRespContentType() { return respContentType; }
    public void setRespContentType(String respContentType) { this.respContentType = respContentType; }

    public String[] getRespHeaders() { return respHeaders; }
    public void setRespHeaders(String[] respHeaders) { this.respHeaders = respHeaders; }

    public boolean isRespHasCacheControl() { return respHasCacheControl; }
    public void setRespHasCacheControl(boolean respHasCacheControl) { this.respHasCacheControl = respHasCacheControl; }

    public String getRespCarrierType() { return respCarrierType; }
    public void setRespCarrierType(String respCarrierType) { this.respCarrierType = respCarrierType; }

    public String getRespCarrierField() { return respCarrierField; }
    public void setRespCarrierField(String respCarrierField) { this.respCarrierField = respCarrierField; }

    public String getRespTemplatePrefix() { return respTemplatePrefix; }
    public void setRespTemplatePrefix(String respTemplatePrefix) { this.respTemplatePrefix = respTemplatePrefix; }

    public String getRespTemplateSuffix() { return respTemplateSuffix; }
    public void setRespTemplateSuffix(String respTemplateSuffix) { this.respTemplateSuffix = respTemplateSuffix; }

    public String getRespTemplate() { return respTemplate; }
    public void setRespTemplate(String respTemplate) { this.respTemplate = respTemplate; }

    public String getRespLeftAnchor() { return respLeftAnchor; }
    public void setRespLeftAnchor(String respLeftAnchor) { this.respLeftAnchor = respLeftAnchor; }

    public String getRespRightAnchor() { return respRightAnchor; }
    public void setRespRightAnchor(String respRightAnchor) { this.respRightAnchor = respRightAnchor; }

    public String getRespFileName() { return respFileName; }
    public void setRespFileName(String respFileName) { this.respFileName = respFileName; }

    public String getRespPartContentType() { return respPartContentType; }
    public void setRespPartContentType(String respPartContentType) { this.respPartContentType = respPartContentType; }

    public String[] getRespExtraFields() { return respExtraFields; }
    public void setRespExtraFields(String[] respExtraFields) { this.respExtraFields = respExtraFields; }

    public String getRespEncoding() { return respEncoding; }
    public void setRespEncoding(String respEncoding) { this.respEncoding = respEncoding; }

    public int getFallbackStatus() { return fallbackStatus; }
    public void setFallbackStatus(int fallbackStatus) { this.fallbackStatus = fallbackStatus; }

    public String getFallbackContentType() { return fallbackContentType; }
    public void setFallbackContentType(String fallbackContentType) { this.fallbackContentType = fallbackContentType; }

    public String getFallbackBody() { return fallbackBody; }
    public void setFallbackBody(String fallbackBody) { this.fallbackBody = fallbackBody; }

    @Override
    public void validate() {
        if (pskHex == null || !pskHex.matches("^[0-9a-fA-F]{64}$")) {
            throw new IllegalArgumentException("psk_hex must be 64 hex characters");
        }
        if (connectorBase64 == null || connectorBase64.isEmpty()) {
            throw new IllegalArgumentException("connectorBase64 is required");
        }
    }
}
