package com.noone.javagen;

import com.google.gson.annotations.SerializedName;

import java.util.ArrayList;
import java.util.List;

public class CliResponse {

    @SerializedName("schema_version")
    public String schemaVersion = "noone.javagen.v1";

    @SerializedName("protocol")
    public String protocol = "noone-nnep-2";

    @SerializedName("connector_sha256")
    public String connectorSha256;

    @SerializedName("traffic_profile_id")
    public String trafficProfileId;

    @SerializedName("traffic_profile_hash")
    public String trafficProfileHash;

    @SerializedName("artifacts")
    public List<Artifact> artifacts = new ArrayList<>();

    @SerializedName("deploy_guide")
    public String deployGuide;

    @SerializedName("rollback_guide")
    public String rollbackGuide;

    @SerializedName("probe")
    public ProbeResult probe;

    public static class ProbeResult {
        @SerializedName("enabled")
        public boolean enabled;

        @SerializedName("method")
        public String method;

        @SerializedName("resp_header_name")
        public String respHeaderName;
    }

    public static class Artifact {
        @SerializedName("filename")
        public String filename;

        @SerializedName("content_type")
        public String contentType;

        @SerializedName("encoding")
        public String encoding;

        @SerializedName("content")
        public String content;

        @SerializedName("sha256")
        public String sha256;
    }
}
