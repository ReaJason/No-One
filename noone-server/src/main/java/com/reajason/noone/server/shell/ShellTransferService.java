package com.reajason.noone.server.shell;

import tools.jackson.core.type.TypeReference;
import tools.jackson.databind.ObjectMapper;
import com.reajason.noone.core.profile.config.HttpProtocolConfig;
import com.reajason.noone.core.profile.config.IdentifierConfig;
import com.reajason.noone.core.profile.config.ProtocolConfig;
import com.reajason.noone.core.profile.config.WebSocketProtocolConfig;
import com.reajason.noone.server.audit.AuditAction;
import com.reajason.noone.server.audit.AuditLog;
import com.reajason.noone.server.audit.AuditModule;
import com.reajason.noone.server.config.AuthorizationService;
import com.reajason.noone.server.profile.ProfileEntity;
import com.reajason.noone.server.profile.ProfileRepository;
import com.reajason.noone.server.project.Project;
import com.reajason.noone.server.project.ProjectRepository;
import com.reajason.noone.server.shell.dto.ShellTransferDtos.*;
import lombok.RequiredArgsConstructor;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;

import java.time.LocalDateTime;
import java.util.*;
import java.util.function.Predicate;
import java.util.stream.Collectors;

import static com.reajason.noone.server.shell.dto.ShellTransferDtos.SCHEMA_VERSION;

@Service
@RequiredArgsConstructor
public class ShellTransferService {

    private static final Set<String> SENSITIVE_HEADERS = Set.of(
            "authorization", "proxy-authorization", "cookie", "set-cookie",
            "x-api-key", "api-key", "x-auth-token"
    );

    private final ShellRepository shellRepository;
    private final ProfileRepository profileRepository;
    private final ProjectRepository projectRepository;
    private final ShellConnectionPool shellConnectionPool;
    private final AuthorizationService authorizationService;
    private final ObjectMapper objectMapper;

    @AuditLog(module = AuditModule.SHELL, action = AuditAction.EXPORT, targetType = "Shell",
            description = "'Exported ' + #result.shells.size() + ' shells'")
    @Transactional(readOnly = true)
    public Bundle export(ExportRequest request) {
        boolean includeSecrets = Boolean.TRUE.equals(request.getIncludeSecrets());
        List<Shell> shells = loadShells(request.getIds());
        Set<Long> profileIds = new TreeSet<>();
        Set<Long> projectIds = new TreeSet<>();
        for (Shell shell : shells) {
            profileIds.add(shell.getProfileId());
            if (shell.getLoaderProfileId() != null) {
                profileIds.add(shell.getLoaderProfileId());
            }
            if (shell.getProjectId() != null) {
                projectIds.add(shell.getProjectId());
            }
        }

        Map<Long, ProfileEntity> profiles = profileRepository.findAllById(profileIds).stream()
                .collect(Collectors.toMap(ProfileEntity::getId, profile -> profile));
        Map<Long, Project> projects = projectRepository.findAllById(projectIds).stream()
                .collect(Collectors.toMap(Project::getId, project -> project));

        List<ProfilePayload> profilePayloads = profileIds.stream()
                .map(profileId -> {
                    ProfileEntity profile = profiles.get(profileId);
                    if (profile == null || Boolean.TRUE.equals(profile.getDeleted())) {
                        throw new IllegalArgumentException("Profile not found: " + profileId);
                    }
                    return toProfilePayload(profile, includeSecrets);
                })
                .sorted(Comparator.comparing(ProfilePayload::getName))
                .toList();

        List<ShellPayload> shellPayloads = shells.stream()
                .map(shell -> toShellPayload(shell, profiles, projects, includeSecrets))
                .toList();

        Bundle bundle = new Bundle();
        bundle.setExportedAt(LocalDateTime.now());
        bundle.setContainsSecrets(includeSecrets);
        bundle.setProfiles(profilePayloads);
        bundle.setShells(shellPayloads);
        return bundle;
    }

    @Transactional(readOnly = true)
    public PreviewResponse preview(ImportRequest request) {
        ImportPlan plan = buildPlan(request);
        PreviewResponse response = new PreviewResponse();
        response.setValid(plan.issues().isEmpty());
        response.setShellCount(request.getShells() == null ? 0 : request.getShells().size());
        response.setProfileCount(request.getProfiles() == null ? 0 : request.getProfiles().size());
        response.setContainsSecrets(plan.containsSecrets());
        response.setIssues(plan.issues());
        response.setShells(plan.shells().stream().map(planned -> {
            ShellPlan item = new ShellPlan();
            item.setName(planned.targetName());
            item.setUrl(planned.payload().getUrl());
            item.setAction(planned.action());
            item.setProjectCode(planned.payload().getProjectCode());
            item.setProfileName(planned.payload().getProfileName());
            item.setLoaderProfileName(planned.payload().getLoaderProfileName());
            return item;
        }).toList());
        return response;
    }

    @AuditLog(module = AuditModule.SHELL, action = AuditAction.IMPORT, targetType = "Shell",
            description = "'Imported ' + #result.createdShells + ' shells'")
    @Transactional
    public ImportResponse importShells(ImportRequest request) {
        ImportPlan plan = buildPlan(request);
        if (!plan.issues().isEmpty()) {
            String message = plan.issues().stream()
                    .map(PreviewIssue::getMessage)
                    .limit(5)
                    .collect(java.util.stream.Collectors.joining("; "));
            throw new IllegalArgumentException("Import validation failed: " + message);
        }

        Map<String, Long> resolvedProfiles = new HashMap<>(plan.existingProfileIds());
        List<ImportResult> results = new ArrayList<>();
        int createdProfiles = 0;
        int updatedProfiles = 0;
        int skippedProfiles = 0;

        for (ProfilePlan profilePlan : plan.profiles()) {
            ProfilePayload payload = profilePlan.payload();
            ProfileEntity profile = profilePlan.existing();
            switch (profilePlan.action()) {
                case "SKIP" -> skippedProfiles++;
                case "UPDATE" -> {
                    applyProfile(profile, payload, profilePlan.targetName());
                    profile = profileRepository.save(profile);
                    updatedProfiles++;
                }
                case "CREATE", "RENAME" -> {
                    profile = new ProfileEntity();
                    applyProfile(profile, payload, profilePlan.targetName());
                    profile = profileRepository.save(profile);
                    createdProfiles++;
                }
                default -> throw new IllegalStateException("Unsupported profile action: " + profilePlan.action());
            }
            resolvedProfiles.put(payload.getName(), profile.getId());
        }

        int createdShells = 0;
        int updatedShells = 0;
        int skippedShells = 0;
        for (PlannedShell planned : plan.shells()) {
            ShellPayload payload = planned.payload();
            Shell shell = planned.existing();
            switch (planned.action()) {
                case "SKIP" -> {
                    skippedShells++;
                    results.add(ImportResult.of(payload.getName(), "SKIP", shell.getId(), "Already exists"));
                }
                case "UPDATE", "CREATE", "RENAME" -> {
                    if (shell == null) {
                        shell = new Shell();
                    }
                    applyShell(shell, payload, planned.targetName(), planned.projectId(), resolvedProfiles);
                    shell = shellRepository.save(shell);
                    shellConnectionPool.evict(shell.getId());
                    if ("UPDATE".equals(planned.action())) {
                        updatedShells++;
                    } else {
                        createdShells++;
                    }
                    results.add(ImportResult.of(shell.getName(), planned.action(), shell.getId(), "Imported"));
                }
                default -> throw new IllegalStateException("Unsupported shell action: " + planned.action());
            }
        }

        ImportResponse response = new ImportResponse();
        response.setSuccess(true);
        response.setCreatedShells(createdShells);
        response.setUpdatedShells(updatedShells);
        response.setSkippedShells(skippedShells);
        response.setCreatedProfiles(createdProfiles);
        response.setUpdatedProfiles(updatedProfiles);
        response.setSkippedProfiles(skippedProfiles);
        response.setResults(results);
        return response;
    }

    private List<Shell> loadShells(List<Long> ids) {
        boolean exportAll = ids == null || ids.isEmpty();
        List<Shell> shells;
        if (exportAll) {
            shells = shellRepository.findAll();
        } else {
            List<Long> distinctIds = ids.stream().filter(Objects::nonNull).distinct().toList();
            shells = shellRepository.findAllById(distinctIds);
            if (shells.size() != distinctIds.size()) {
                throw new IllegalArgumentException("One or more shells were not found");
            }
        }
        List<Shell> activeShells = shells.stream()
                .filter(shell -> !shell.isDeleted())
                .sorted(Comparator.comparing(Shell::getId))
                .toList();
        if (!exportAll && activeShells.size() != shells.size()) {
            throw new IllegalArgumentException("One or more shells were not found");
        }

        Set<Long> visibleProjectIds = authorizationService.getVisibleProjectIds();
        List<Shell> accessibleShells = activeShells.stream()
                .filter(shell -> shell.getProjectId() == null || visibleProjectIds.contains(shell.getProjectId()))
                .toList();
        if (!exportAll && accessibleShells.size() != activeShells.size()) {
            throw new IllegalArgumentException("One or more shells are not accessible");
        }
        return accessibleShells;
    }

    private ImportPlan buildPlan(ImportRequest request) {
        List<PreviewIssue> issues = new ArrayList<>();
        if (request == null) {
            issues.add(issue("INVALID_REQUEST", "Import request is required", null, null));
            return new ImportPlan(List.of(), List.of(), issues, false, Map.of());
        }
        if (!Objects.equals(SCHEMA_VERSION, request.getSchemaVersion())) {
            issues.add(issue("UNSUPPORTED_SCHEMA", "Unsupported schema version", null, null));
        }

        List<ProfilePayload> profiles = request.getProfiles() == null ? List.of() : request.getProfiles();
        List<ShellPayload> shells = request.getShells() == null ? List.of() : request.getShells();
        ImportOptions options = request.getOptions() == null ? new ImportOptions() : request.getOptions();
        ConflictStrategy strategy = options.getConflictStrategy() == null
                ? ConflictStrategy.SKIP : options.getConflictStrategy();
        boolean createMissingProfiles = !Boolean.FALSE.equals(options.getCreateMissingProfiles());

        Map<String, ProfilePlan> profilePlans = new LinkedHashMap<>();
        Map<String, Long> existingProfileIds = new HashMap<>();
        Map<String, Optional<ProfileEntity>> profileCache = new HashMap<>();
        Map<String, Optional<Project>> projectCache = new HashMap<>();
        Map<Long, Boolean> projectAccessCache = new HashMap<>();
        Set<String> reservedProfileNames = new HashSet<>();
        for (ProfilePayload payload : profiles) {
            if (!hasText(payload.getName())) {
                issues.add(issue("INVALID_PROFILE", "Profile name is required", null, null));
                continue;
            }
            if (!reservedProfileNames.add(payload.getName())) {
                issues.add(issue("DUPLICATE_PROFILE", "Duplicate profile in import: " + payload.getName(), null, payload.getName()));
                continue;
            }

            Optional<ProfileEntity> existing = profileCache.computeIfAbsent(
                    payload.getName(), profileRepository::findByNameAndDeletedFalse);
            String action;
            String targetName = payload.getName();
            String issueCode = "PROFILE_SECRET_OR_MAPPING";
            String issueMessage = null;
            if (payload.getProtocolType() != null && payload.getProtocolConfig() != null
                    && payload.getProtocolConfig().getProtocolType() != payload.getProtocolType()) {
                action = "INVALID";
                issueCode = "PROFILE_CONFIG_MISMATCH";
                issueMessage = "Profile protocol type does not match its configuration: " + payload.getName();
            } else if (existing.isPresent()) {
                action = switch (strategy) {
                    case SKIP -> "SKIP";
                    case UPDATE -> "UPDATE";
                    case RENAME -> {
                        if (!hasText(payload.getPasswordHash())) {
                            issueMessage = "Profile password is required to rename an existing profile: " + payload.getName();
                            yield "INVALID";
                        }
                        targetName = uniqueName(payload.getName(), reservedProfileNames,
                                name -> profileRepository.existsByNameAndDeletedFalse(name));
                        yield "RENAME";
                    }
                };
            } else if (!createMissingProfiles) {
                action = "INVALID";
                issueMessage = "Profile does not exist on target: " + payload.getName();
            } else if (!hasText(payload.getPasswordHash())) {
                action = "INVALID";
                issueMessage = "Profile password is required to create missing profile: " + payload.getName();
            } else {
                action = "CREATE";
            }
            if (issueMessage != null) {
                issues.add(issue(issueCode, issueMessage, null, payload.getName()));
            }
            reservedProfileNames.add(targetName);
            existing.ifPresent(profile -> existingProfileIds.put(payload.getName(), profile.getId()));
            profilePlans.put(payload.getName(), new ProfilePlan(payload, action, targetName, existing.orElse(null), issueMessage));
        }

        List<PlannedShell> plannedShells = new ArrayList<>();
        Set<String> shellKeys = new HashSet<>();
        Set<String> reservedShellNames = new HashSet<>();
        for (ShellPayload payload : shells) {
            String shellName = hasText(payload.getName()) ? payload.getName().trim() : "(unnamed)";
            int issuesBefore = issues.size();
            if (!hasText(payload.getName()) || !hasText(payload.getUrl()) || payload.getLanguage() == null
                    || payload.getStaging() == null) {
                issues.add(issue("INVALID_SHELL", "Shell name, URL, language and staging are required", shellName, payload.getProfileName()));
            }

            Long projectId = null;
            if (hasText(payload.getProjectCode())) {
                Optional<Project> project = projectCache.computeIfAbsent(
                        payload.getProjectCode(), projectRepository::findByCodeAndDeletedFalse);
                if (project.isEmpty()) {
                    issues.add(issue("PROJECT_NOT_FOUND", "Project does not exist on target: " + payload.getProjectCode(), shellName, payload.getProfileName()));
                } else {
                    projectId = project.get().getId();
                    if (!projectAccessCache.computeIfAbsent(projectId, authorizationService::canAccessProject)) {
                        issues.add(issue("PROJECT_FORBIDDEN", "Project is not accessible: " + payload.getProjectCode(), shellName, payload.getProfileName()));
                    }
                }
            }

            ProfilePlan profilePlan = resolveProfile(payload.getProfileName(), profilePlans, existingProfileIds,
                    profileCache, issues, shellName, "Profile");
            ProfilePlan loaderProfilePlan = null;
            if (Boolean.TRUE.equals(payload.getStaging())) {
                loaderProfilePlan = resolveProfile(payload.getLoaderProfileName(), profilePlans, existingProfileIds,
                        profileCache, issues, shellName, "Loader profile");
            }

            String shellKey = payload.getName() + "\u0000" + payload.getUrl() + "\u0000" + projectId;
            if (!shellKeys.add(shellKey)) {
                issues.add(issue("DUPLICATE_SHELL", "Duplicate shell in import: " + shellName, shellName, payload.getProfileName()));
            }

            String action = "INVALID";
            String targetName = payload.getName();
            Shell existing = null;
            boolean profilesReady = profilePlan != null && (!Boolean.TRUE.equals(payload.getStaging()) || loaderProfilePlan != null);
            if (issues.size() == issuesBefore && profilesReady) {
                existing = findExistingShell(payload.getName(), payload.getUrl(), projectId);
                if (existing == null) {
                    action = "CREATE";
                } else {
                    action = switch (strategy) {
                        case SKIP -> "SKIP";
                        case UPDATE -> "UPDATE";
                        case RENAME -> {
                            targetName = uniqueName(payload.getName(), reservedShellNames,
                                    name -> shellRepository.existsByNameAndDeletedFalse(name));
                            yield "RENAME";
                        }
                    };
                }
            }
            reservedShellNames.add(targetName);
            plannedShells.add(new PlannedShell(payload, action, targetName, existing, projectId,
                    issues.size() == issuesBefore ? null : "Shell validation failed"));
        }

        boolean containsSecrets = profiles.stream().anyMatch(this::containsProfileSecrets)
                || shells.stream().anyMatch(this::containsShellSecrets);
        return new ImportPlan(List.copyOf(profilePlans.values()), List.copyOf(plannedShells), issues,
                containsSecrets, existingProfileIds);
    }

    private Shell findExistingShell(String name, String url, Long projectId) {
        if (projectId == null) {
            return shellRepository.findByNameAndUrlAndProjectIdIsNullAndDeletedFalse(name, url).orElse(null);
        }
        return shellRepository.findByNameAndUrlAndProjectIdAndDeletedFalse(name, url, projectId).orElse(null);
    }

    private ProfilePlan resolveProfile(String name, Map<String, ProfilePlan> profilePlans,
                                       Map<String, Long> existingProfileIds,
                                       Map<String, Optional<ProfileEntity>> profileCache,
                                       List<PreviewIssue> issues, String shellName, String label) {
        if (!hasText(name)) {
            issues.add(issue("PROFILE_REQUIRED", label + " is required", shellName, null));
            return null;
        }
        ProfilePlan planned = profilePlans.get(name);
        if (planned != null) {
            if (planned.issue() != null) {
                issues.add(issue("PROFILE_INVALID", planned.issue(), shellName, name));
                return null;
            }
            return planned;
        }
        Optional<ProfileEntity> existing = profileCache.computeIfAbsent(
                name, profileRepository::findByNameAndDeletedFalse);
        if (existing.isPresent()) {
            existingProfileIds.put(name, existing.get().getId());
            return new ProfilePlan(null, "EXISTING", name, existing.get(), null);
        }
        issues.add(issue("PROFILE_NOT_FOUND", label + " does not exist on target: " + name, shellName, name));
        return null;
    }

    private void applyProfile(ProfileEntity profile, ProfilePayload payload, String targetName) {
        profile.setName(targetName);
        profile.setProtocolType(payload.getProtocolType());
        profile.setIdentifier(copyIdentifier(payload.getIdentifier()));
        profile.setProtocolConfig(copyProtocolConfig(payload.getProtocolConfig()));
        profile.setRequestTransformations(copyList(payload.getRequestTransformations()));
        profile.setResponseTransformations(copyList(payload.getResponseTransformations()));
        if (hasText(payload.getPasswordHash())) {
            profile.setPassword(payload.getPasswordHash());
        }
        profile.setDeleted(false);
    }

    private void applyShell(Shell shell, ShellPayload payload, String targetName, Long projectId,
                            Map<String, Long> resolvedProfiles) {
        shell.setName(targetName);
        shell.setUrl(payload.getUrl());
        shell.setStaging(Boolean.TRUE.equals(payload.getStaging()));
        shell.setShellType(payload.getShellType());
        shell.setInterfaceName(payload.getInterfaceName());
        shell.setLanguage(payload.getLanguage());
        shell.setTags(payload.getTags());
        shell.setProjectId(projectId);
        shell.setProfileId(resolvedProfiles.get(payload.getProfileName()));
        shell.setLoaderProfileId(Boolean.TRUE.equals(payload.getStaging())
                ? resolvedProfiles.get(payload.getLoaderProfileName()) : null);
        shell.setClientConfig(copyMap(payload.getClientConfig()));
        shell.setProxyUrl(null);
        shell.setCustomHeaders(null);
        shell.setConnectTimeoutMs(null);
        shell.setReadTimeoutMs(null);
        shell.setSkipSslVerify(null);
        shell.setMaxRetries(null);
        shell.setRetryDelayMs(null);
        shell.setRemark(payload.getRemark());
        shell.setStatus(ShellStatus.DISCONNECTED);
        shell.setBasicInfo(null);
        shell.setOs(null);
        shell.setArch(null);
        shell.setRuntimeVersion(null);
        shell.setLastOnlineAt(null);
        shell.setLastOperatorId(null);
        shell.setDeleted(false);
    }

    private ProfilePayload toProfilePayload(ProfileEntity profile, boolean includeSecrets) {
        ProfilePayload payload = new ProfilePayload();
        payload.setSourceId(profile.getId());
        payload.setName(profile.getName());
        payload.setProtocolType(profile.getProtocolType());
        IdentifierConfig identifier = copyIdentifier(profile.getIdentifier());
        if (!includeSecrets && identifier != null) {
            identifier.setValue(null);
        }
        payload.setIdentifier(identifier);
        payload.setProtocolConfig(copyProtocolConfig(profile.getProtocolConfig(), includeSecrets));
        payload.setRequestTransformations(copyList(profile.getRequestTransformations()));
        payload.setResponseTransformations(copyList(profile.getResponseTransformations()));
        payload.setPasswordHash(includeSecrets ? profile.getPassword() : null);
        return payload;
    }

    private ShellPayload toShellPayload(Shell shell, Map<Long, ProfileEntity> profiles,
                                        Map<Long, Project> projects, boolean includeSecrets) {
        ShellPayload payload = new ShellPayload();
        payload.setSourceId(shell.getId());
        payload.setName(shell.getName());
        payload.setUrl(includeSecrets ? shell.getUrl() : redactUrlCredentials(shell.getUrl()));
        payload.setStaging(Boolean.TRUE.equals(shell.getStaging()));
        payload.setShellType(shell.getShellType());
        payload.setInterfaceName(shell.getInterfaceName());
        payload.setLanguage(shell.getLanguage());
        payload.setTags(shell.getTags());
        if (shell.getProjectId() != null) {
            Project project = projects.get(shell.getProjectId());
            if (project == null || Boolean.TRUE.equals(project.getDeleted())) {
                throw new IllegalArgumentException("Project not found: " + shell.getProjectId());
            }
            payload.setProjectCode(project.getCode());
            payload.setProjectName(project.getName());
        }
        ProfileEntity profile = profiles.get(shell.getProfileId());
        if (profile == null) {
            throw new IllegalArgumentException("Profile not found: " + shell.getProfileId());
        }
        payload.setProfileName(profile.getName());
        if (shell.getLoaderProfileId() != null) {
            ProfileEntity loaderProfile = profiles.get(shell.getLoaderProfileId());
            if (loaderProfile == null) {
                throw new IllegalArgumentException("Loader profile not found: " + shell.getLoaderProfileId());
            }
            payload.setLoaderProfileName(loaderProfile.getName());
        }
        payload.setClientConfig(copyMap(ShellClientConfigCompat.effectiveConfig(shell), includeSecrets));
        payload.setRemark(shell.getRemark());
        return payload;
    }

    private IdentifierConfig copyIdentifier(IdentifierConfig source) {
        if (source == null) {
            return null;
        }
        return new IdentifierConfig(source.getLocation(), source.getOperator(), source.getName(), source.getValue());
    }

    private ProtocolConfig copyProtocolConfig(ProtocolConfig source) {
        return copyProtocolConfig(source, true);
    }

    private ProtocolConfig copyProtocolConfig(ProtocolConfig source, boolean includeSecrets) {
        if (source == null) {
            return null;
        }
        ProtocolConfig copy = objectMapper.convertValue(source, ProtocolConfig.class);
        if (!includeSecrets) {
            if (copy instanceof HttpProtocolConfig http) {
                sanitizeHeaders(http.getRequestHeaders());
                sanitizeHeaders(http.getResponseHeaders());
            } else if (copy instanceof WebSocketProtocolConfig webSocket) {
                sanitizeHeaders(webSocket.getHandshakeHeaders());
            }
        }
        return copy;
    }

    private Map<String, Object> copyMap(Map<String, Object> source) {
        return copyMap(source, true);
    }

    private Map<String, Object> copyMap(Map<String, Object> source, boolean includeSecrets) {
        if (source == null) {
            return null;
        }
        Map<String, Object> copy = objectMapper.convertValue(source, new TypeReference<Map<String, Object>>() {});
        if (!includeSecrets) {
            copy.keySet().removeIf(key -> "clientCertificate".equalsIgnoreCase(key)
                    || "clientCertificatePassword".equalsIgnoreCase(key));
            if (copy.get("proxyUrl") instanceof String proxyUrl) {
                copy.put("proxyUrl", redactUrlCredentials(proxyUrl));
            }
            Object headers = copy.get("customHeaders");
            if (headers instanceof Map<?, ?> headerMap) {
                Map<String, Object> sanitized = new LinkedHashMap<>();
                headerMap.forEach((key, value) -> {
                    if (!SENSITIVE_HEADERS.contains(String.valueOf(key).toLowerCase(Locale.ROOT))) {
                        sanitized.put(String.valueOf(key), value);
                    }
                });
                copy.put("customHeaders", sanitized);
            }
        }
        return copy;
    }

    private String redactUrlCredentials(String url) {
        if (url == null) {
            return null;
        }
        int authorityStart = url.indexOf("://") + 3;
        if (authorityStart < 3) {
            return url;
        }
        int authorityEnd = url.length();
        for (int index = authorityStart; index < url.length(); index++) {
            char value = url.charAt(index);
            if (value == '/' || value == '?' || value == '#') {
                authorityEnd = index;
                break;
            }
        }
        int credentialsEnd = url.lastIndexOf('@', authorityEnd - 1);
        return credentialsEnd >= authorityStart
                ? url.substring(0, authorityStart) + url.substring(credentialsEnd + 1)
                : url;
    }

    private void sanitizeHeaders(Map<String, String> headers) {
        if (headers != null) {
            headers.keySet().removeIf(key -> SENSITIVE_HEADERS.contains(key.toLowerCase(Locale.ROOT)));
        }
    }

    private List<String> copyList(List<String> source) {
        return source == null ? null : new ArrayList<>(source);
    }

    private boolean containsProfileSecrets(ProfilePayload payload) {
        return hasText(payload.getPasswordHash())
                || payload.getIdentifier() != null && hasText(payload.getIdentifier().getValue())
                || containsProtocolHeaderSecrets(payload.getProtocolConfig());
    }

    private boolean containsShellSecrets(ShellPayload payload) {
        if (hasUrlCredentials(payload.getUrl())) {
            return true;
        }
        Map<String, Object> config = payload.getClientConfig();
        if (config == null) {
            return false;
        }
        if (config.get("proxyUrl") instanceof String proxyUrl && hasUrlCredentials(proxyUrl)) {
            return true;
        }
        for (Map.Entry<String, Object> entry : config.entrySet()) {
            if ("clientCertificate".equalsIgnoreCase(entry.getKey())
                    || "clientCertificatePassword".equalsIgnoreCase(entry.getKey())) {
                return true;
            }
        }
        return config.get("customHeaders") instanceof Map<?, ?> headers
                && headers.entrySet().stream().anyMatch(entry ->
                SENSITIVE_HEADERS.contains(String.valueOf(entry.getKey()).toLowerCase(Locale.ROOT)));
    }

    private boolean hasUrlCredentials(String url) {
        return url != null && !url.equals(redactUrlCredentials(url));
    }

    private boolean containsProtocolHeaderSecrets(ProtocolConfig config) {
        if (config instanceof HttpProtocolConfig http) {
            return hasSensitiveHeaders(http.getRequestHeaders()) || hasSensitiveHeaders(http.getResponseHeaders());
        }
        if (config instanceof WebSocketProtocolConfig webSocket) {
            return hasSensitiveHeaders(webSocket.getHandshakeHeaders());
        }
        return false;
    }

    private boolean hasSensitiveHeaders(Map<String, String> headers) {
        return headers != null && headers.entrySet().stream()
                .anyMatch(entry -> SENSITIVE_HEADERS.contains(entry.getKey().toLowerCase(Locale.ROOT)));
    }

    private String uniqueName(String base, Set<String> reserved, Predicate<String> exists) {
        for (int index = 2; index < 1000; index++) {
            String candidate = base + " (" + index + ")";
            if (!reserved.contains(candidate) && !exists.test(candidate)) {
                return candidate;
            }
        }
        throw new IllegalArgumentException("Unable to allocate a unique name for: " + base);
    }

    private PreviewIssue issue(String code, String message, String shellName, String profileName) {
        PreviewIssue issue = new PreviewIssue();
        issue.setCode(code);
        issue.setMessage(message);
        issue.setShellName(shellName);
        issue.setProfileName(profileName);
        return issue;
    }

    private boolean hasText(String value) {
        return value != null && !value.isBlank();
    }

    private record ProfilePlan(ProfilePayload payload, String action, String targetName,
                               ProfileEntity existing, String issue) {
    }

    private record PlannedShell(ShellPayload payload, String action, String targetName, Shell existing,
                                Long projectId, String issue) {
    }

    private record ImportPlan(List<ProfilePlan> profiles, List<PlannedShell> shells,
                              List<PreviewIssue> issues, boolean containsSecrets,
                              Map<String, Long> existingProfileIds) {
    }
}
