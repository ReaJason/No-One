package com.noone.javagen;

import com.google.gson.annotations.SerializedName;

import java.util.Map;

public class CliRequest {

    @SerializedName("schema_version")
    public String schemaVersion;

    @SerializedName("container")
    public String container;

    @SerializedName("component")
    public String component;

    @SerializedName("server_version")
    public String serverVersion;

    @SerializedName("target_jdk")
    public int targetJdk;

    @SerializedName("debug")
    public Boolean debug;

    @SerializedName("by_pass_java_module")
    public Boolean byPassJavaModule;

    @SerializedName("shrink")
    public Boolean shrink;

    @SerializedName("lambda_suffix")
    public Boolean lambdaSuffix;

    @SerializedName("static_initialize")
    public Boolean staticInitialize;

    @SerializedName("injector_helper_class_name")
    public String injectorHelperClassName;

    @SerializedName("obfuscation")
    public ObfuscationOptions obfuscation;

    @SerializedName("obfuscation_scope")
    public String obfuscationScope;

    @SerializedName("packer")
    public String packer;

    /** "noone" (default) or "suo5" memory-shell tool. */
    @SerializedName("shell_tool")
    public String shellTool;

    /** Suo5 traffic gate header name (default User-Agent). */
    @SerializedName("suo5_header_name")
    public String suo5HeaderName;

    /** Suo5 traffic gate header value (empty lets memshell-party sample a random value). */
    @SerializedName("suo5_header_value")
    public String suo5HeaderValue;

    @SerializedName("url_pattern")
    public String urlPattern;

    @SerializedName("class_name")
    public String className;

    @SerializedName("traffic_match")
    public TrafficMatch trafficMatch;

    @SerializedName("traffic_profile")
    public TrafficProfile trafficProfile;

    @SerializedName("probe")
    public ProbeOptions probe;

    @SerializedName("psk_hex")
    public String pskHex;

    @SerializedName("site_base_id_hex")
    public String siteBaseIdHex;

    public static class ProbeOptions {
        @SerializedName("enabled")
        public boolean enabled;

        @SerializedName("method")
        public String method;

        @SerializedName("resp_header_name")
        public String respHeaderName;
    }

    public static class TrafficMatch {
        @SerializedName("mode")
        public String mode;

        @SerializedName("name")
        public String name;

        @SerializedName("value")
        public String value;
    }

    public static class ObfuscationOptions {
        @SerializedName("enabled")
        public boolean enabled;
    }

    public static class TrafficProfile {
        @SerializedName("id")
        public String id;
        @SerializedName("name")
        public String name;
        @SerializedName("hash")
        public String hash;
        @SerializedName("request")
        public RequestSpec request;
        @SerializedName("response")
        public ResponseSpec response;
    }

    public static class RequestSpec {
        @SerializedName("method")
        public String method;
        @SerializedName("content_type")
        public String contentType;
        @SerializedName("match")
        public TrafficRule[] match;
        @SerializedName("encoding")
        public String encoding;
        @SerializedName("carrier")
        public Carrier carrier;
        @SerializedName("headers")
        public Map<String, String> headers;
        @SerializedName("query_params")
        public Map<String, String> queryParams;
        @SerializedName("cookies")
        public Map<String, String> cookies;
    }

    public static class ResponseSpec {
        @SerializedName("status_code")
        public int statusCode;
        @SerializedName("content_type")
        public String contentType;
        @SerializedName("headers")
        public Map<String, String> headers;
        @SerializedName("carrier")
        public Carrier carrier;
        @SerializedName("encoding")
        public String encoding;
        @SerializedName("fallback_status")
        public int fallbackStatus;
        @SerializedName("fallback_content_type")
        public String fallbackContentType;
        @SerializedName("fallback_body")
        public String fallbackBody;
    }

    public static class Carrier {
        @SerializedName("type")
        public String type;
        @SerializedName("template")
        public String template;
        @SerializedName("left_anchor")
        public String leftAnchor;
        @SerializedName("right_anchor")
        public String rightAnchor;
        @SerializedName("field_name")
        public String fieldName;
        @SerializedName("file_name")
        public String fileName;
        @SerializedName("part_content_type")
        public String partContentType;
        @SerializedName("extra_fields")
        public Map<String, String> extraFields;
    }

    public static class TrafficRule {
        @SerializedName("location")
        public String location;
        @SerializedName("name")
        public String name;
        @SerializedName("op")
        public String op;
        @SerializedName("value")
        public String value;
    }
}
