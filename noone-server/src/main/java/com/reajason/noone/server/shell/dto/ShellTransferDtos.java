package com.reajason.noone.server.shell.dto;

import com.reajason.noone.core.profile.config.IdentifierConfig;
import com.reajason.noone.core.profile.config.ProtocolConfig;
import com.reajason.noone.core.profile.config.ProtocolType;
import com.reajason.noone.server.shell.ShellLanguage;
import jakarta.validation.Valid;
import jakarta.validation.constraints.NotBlank;
import jakarta.validation.constraints.NotNull;
import jakarta.validation.constraints.Size;
import lombok.Data;

import java.time.LocalDateTime;
import java.util.List;
import java.util.Map;

public final class ShellTransferDtos {

    public static final int SCHEMA_VERSION = 1;
    private static final int MAX_ITEMS = 2000;

    private ShellTransferDtos() {
    }

    @Data
    public static class ExportRequest {
        private List<Long> ids;
        private Boolean includeSecrets;
    }

    @Data
    public static class Bundle {
        private int schemaVersion = SCHEMA_VERSION;
        private LocalDateTime exportedAt;
        private boolean containsSecrets;
        private List<ProfilePayload> profiles;
        private List<ShellPayload> shells;
    }

    @Data
    public static class ProfilePayload {
        private Long sourceId;
        @NotBlank
        private String name;
        @NotNull
        private ProtocolType protocolType;
        private IdentifierConfig identifier;
        @NotNull
        private ProtocolConfig protocolConfig;
        private List<String> requestTransformations;
        private List<String> responseTransformations;
        private String passwordHash;
    }

    @Data
    public static class ShellPayload {
        private Long sourceId;
        @NotBlank
        private String name;
        @NotBlank
        private String url;
        @NotNull
        private Boolean staging;
        private String shellType;
        private String interfaceName;
        @NotNull
        private ShellLanguage language;
        private String tags;
        private String projectCode;
        private String projectName;
        @NotBlank
        private String profileName;
        private String loaderProfileName;
        private Map<String, Object> clientConfig;
        private String remark;
    }

    public enum ConflictStrategy {
        SKIP,
        UPDATE,
        RENAME
    }

    @Data
    public static class ImportOptions {
        private Boolean createMissingProfiles;
        private ConflictStrategy conflictStrategy;

        public ImportOptions() {
            this.createMissingProfiles = true;
            this.conflictStrategy = ConflictStrategy.SKIP;
        }
    }

    @Data
    public static class ImportRequest {
        @NotNull
        private Integer schemaVersion;
        @NotNull
        @Size(max = MAX_ITEMS)
        private List<@Valid ProfilePayload> profiles;
        @NotNull
        @Size(max = MAX_ITEMS)
        private List<@Valid ShellPayload> shells;
        @NotNull
        @Valid
        private ImportOptions options;
    }

    @Data
    public static class PreviewIssue {
        private String code;
        private String message;
        private String shellName;
        private String profileName;
    }

    @Data
    public static class ShellPlan {
        private String name;
        private String url;
        private String action;
        private String projectCode;
        private String profileName;
        private String loaderProfileName;
    }

    @Data
    public static class PreviewResponse {
        private boolean valid;
        private int shellCount;
        private int profileCount;
        private boolean containsSecrets;
        private List<PreviewIssue> issues;
        private List<ShellPlan> shells;
    }

    @Data
    public static class ImportResult {
        private String name;
        private String action;
        private Long id;
        private String message;

        public static ImportResult of(String name, String action, Long id, String message) {
            ImportResult result = new ImportResult();
            result.setName(name);
            result.setAction(action);
            result.setId(id);
            result.setMessage(message);
            return result;
        }
    }

    @Data
    public static class ImportResponse {
        private boolean success;
        private int createdShells;
        private int updatedShells;
        private int skippedShells;
        private int createdProfiles;
        private int updatedProfiles;
        private int skippedProfiles;
        private List<ImportResult> results;
    }
}
