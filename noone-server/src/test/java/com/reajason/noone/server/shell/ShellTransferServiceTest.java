package com.reajason.noone.server.shell;

import tools.jackson.databind.ObjectMapper;
import com.reajason.noone.core.profile.config.HttpProtocolConfig;
import com.reajason.noone.core.profile.config.IdentifierConfig;
import com.reajason.noone.core.profile.config.IdentifierLocation;
import com.reajason.noone.core.profile.config.IdentifierOperator;
import com.reajason.noone.core.profile.config.ProtocolType;
import com.reajason.noone.core.profile.config.WebSocketProtocolConfig;
import com.reajason.noone.server.config.AuthorizationService;
import com.reajason.noone.server.profile.ProfileEntity;
import com.reajason.noone.server.profile.ProfileRepository;
import com.reajason.noone.server.project.Project;
import com.reajason.noone.server.project.ProjectRepository;
import com.reajason.noone.server.shell.dto.ShellTransferDtos.*;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.Optional;
import java.util.Set;

import static com.reajason.noone.server.shell.dto.ShellTransferDtos.SCHEMA_VERSION;
import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.*;

class ShellTransferServiceTest {

    private ShellTransferService service;
    private ShellRepository shellRepository;
    private ProfileRepository profileRepository;
    private ProjectRepository projectRepository;
    private ShellConnectionPool shellConnectionPool;
    private AuthorizationService authorizationService;

    @BeforeEach
    void setUp() {
        shellRepository = mock(ShellRepository.class);
        profileRepository = mock(ProfileRepository.class);
        projectRepository = mock(ProjectRepository.class);
        shellConnectionPool = mock(ShellConnectionPool.class);
        authorizationService = mock(AuthorizationService.class);
        when(authorizationService.getVisibleProjectIds()).thenReturn(Set.of(20L));
        service = new ShellTransferService(shellRepository, profileRepository, projectRepository,
                shellConnectionPool, authorizationService, new ObjectMapper());
        when(shellRepository.save(any(Shell.class))).thenAnswer(invocation -> {
            Shell shell = invocation.getArgument(0);
            shell.setId(200L);
            return shell;
        });
        when(profileRepository.save(any(ProfileEntity.class))).thenAnswer(invocation -> {
            ProfileEntity profile = invocation.getArgument(0);
            profile.setId(100L);
            return profile;
        });
    }

    @Test
    void shouldRedactSensitiveConfigurationByDefault() {
        Shell shell = shell();
        ProfileEntity profile = profile();
        Project project = project();
        when(shellRepository.findAllById(List.of(1L))).thenReturn(List.of(shell));
        when(profileRepository.findAllById(any())).thenReturn(List.of(profile));
        when(projectRepository.findAllById(any())).thenReturn(List.of(project));
        ExportRequest request = new ExportRequest();
        request.setIds(List.of(1L));
        request.setIncludeSecrets(false);

        Bundle bundle = service.export(request);

        assertFalse(bundle.isContainsSecrets());
        ProfilePayload exportedProfile = bundle.getProfiles().getFirst();
        assertNull(exportedProfile.getPasswordHash());
        assertNull(exportedProfile.getIdentifier().getValue());
        HttpProtocolConfig protocolConfig = (HttpProtocolConfig) exportedProfile.getProtocolConfig();
        assertFalse(protocolConfig.getRequestHeaders().containsKey("Authorization"));
        assertEquals("visible", protocolConfig.getRequestHeaders().get("X-Visible"));

        ShellPayload exportedShell = bundle.getShells().getFirst();
        assertEquals("LAB", exportedShell.getProjectCode());
        assertEquals("default", exportedShell.getProfileName());
        assertFalse(exportedShell.getClientConfig().containsKey("clientCertificate"));
        assertFalse(exportedShell.getClientConfig().containsKey("clientCertificatePassword"));
        Map<?, ?> headers = (Map<?, ?>) exportedShell.getClientConfig().get("customHeaders");
        assertFalse(headers.containsKey("Authorization"));
        assertEquals("visible", headers.get("X-Visible"));
    }

    @Test
    void shouldIncludeSensitiveConfigurationOnlyWhenRequested() {
        Shell shell = shell();
        ProfileEntity profile = profile();
        Project project = project();
        when(shellRepository.findAllById(List.of(1L))).thenReturn(List.of(shell));
        when(profileRepository.findAllById(any())).thenReturn(List.of(profile));
        when(projectRepository.findAllById(any())).thenReturn(List.of(project));
        ExportRequest request = new ExportRequest();
        request.setIds(List.of(1L));
        request.setIncludeSecrets(true);

        Bundle bundle = service.export(request);

        assertTrue(bundle.isContainsSecrets());
        assertEquals("$2a$10$hash", bundle.getProfiles().getFirst().getPasswordHash());
        assertEquals("identifier-secret", bundle.getProfiles().getFirst().getIdentifier().getValue());
        assertEquals("certificate", bundle.getShells().getFirst().getClientConfig().get("clientCertificate"));
        Map<?, ?> headers = (Map<?, ?>) bundle.getShells().getFirst().getClientConfig().get("customHeaders");
        assertEquals("Bearer token", headers.get("Authorization"));
    }

    @Test
    void shouldExportLegacyConfigurationAndRedactUrlCredentials() {
        Shell shell = shell();
        shell.setUrl("http://user:password@localhost/shell");
        shell.setClientConfig(null);
        shell.setProxyUrl("http://proxy-user:proxy-password@localhost:8080");
        shell.setCustomHeaders(new HashMap<>(Map.of(
                "Authorization", "Bearer legacy-token",
                "X-Legacy", "visible")));
        shell.setConnectTimeoutMs(3000);
        ProfileEntity profile = profile();
        Project project = project();
        when(shellRepository.findAllById(List.of(1L))).thenReturn(List.of(shell));
        when(profileRepository.findAllById(any())).thenReturn(List.of(profile));
        when(projectRepository.findAllById(any())).thenReturn(List.of(project));
        ExportRequest request = new ExportRequest();
        request.setIds(List.of(1L));

        Bundle bundle = service.export(request);

        ShellPayload exportedShell = bundle.getShells().getFirst();
        assertEquals("http://localhost/shell", exportedShell.getUrl());
        assertEquals("http://localhost:8080", exportedShell.getClientConfig().get("proxyUrl"));
        assertEquals(3000, exportedShell.getClientConfig().get("connectTimeoutMs"));
        Map<?, ?> headers = (Map<?, ?>) exportedShell.getClientConfig().get("customHeaders");
        assertFalse(headers.containsKey("Authorization"));
        assertEquals("visible", headers.get("X-Legacy"));
    }

    @Test
    void shouldRejectExportOfInaccessibleProject() {
        Shell shell = shell();
        when(shellRepository.findAllById(List.of(1L))).thenReturn(List.of(shell));
        when(authorizationService.getVisibleProjectIds()).thenReturn(Set.of());
        ExportRequest request = new ExportRequest();
        request.setIds(List.of(1L));

        assertThrows(IllegalArgumentException.class, () -> service.export(request));
    }

    @Test
    void shouldBlockPreviewWhenProfileProtocolTypeDoesNotMatchConfiguration() {
        ProfilePayload profilePayload = profilePayload();
        profilePayload.setProtocolConfig(new WebSocketProtocolConfig());

        PreviewResponse preview = service.preview(importRequest(List.of(profilePayload), List.of()));

        assertFalse(preview.isValid());
        assertTrue(preview.getIssues().stream().anyMatch(issue ->
                "PROFILE_CONFIG_MISMATCH".equals(issue.getCode())));
    }

    @Test
    void shouldReplaceLegacyConfigurationWhenUpdatingImportedShell() {
        ProfileEntity existingProfile = profile();
        Shell existingShell = shell();
        existingShell.setClientConfig(Map.of("readTimeoutMs", 1000));
        existingShell.setProxyUrl("http://old-proxy:8080");
        existingShell.setCustomHeaders(Map.of("Authorization", "old-token"));
        existingShell.setConnectTimeoutMs(1000);
        existingShell.setReadTimeoutMs(1000);
        existingShell.setSkipSslVerify(true);
        existingShell.setMaxRetries(3);
        existingShell.setRetryDelayMs(500L);
        when(profileRepository.findByNameAndDeletedFalse("default")).thenReturn(Optional.of(existingProfile));
        when(shellRepository.findByNameAndUrlAndProjectIdIsNullAndDeletedFalse(
                "web", "http://localhost/shell")).thenReturn(Optional.of(existingShell));
        ShellPayload payload = shellPayload();
        payload.setClientConfig(Map.of("proxyUrl", "http://new-proxy:8080"));
        ImportRequest request = importRequest(List.of(), List.of(payload));
        request.getOptions().setConflictStrategy(ConflictStrategy.UPDATE);

        service.importShells(request);

        verify(shellRepository).save(argThat(saved ->
                saved.getProxyUrl() == null
                        && saved.getCustomHeaders() == null
                        && saved.getConnectTimeoutMs() == null
                        && saved.getReadTimeoutMs() == null
                        && saved.getSkipSslVerify() == null
                        && saved.getMaxRetries() == null
                        && saved.getRetryDelayMs() == null
                        && "http://new-proxy:8080".equals(saved.getClientConfig().get("proxyUrl"))));
    }

    @Test
    void shouldBlockPreviewWhenProjectOrProfileSecretIsMissing() {
        ProfilePayload profilePayload = profilePayload();
        profilePayload.setPasswordHash(null);
        ShellPayload shellPayload = shellPayload();
        shellPayload.setProjectCode("MISSING");
        shellPayload.setStaging(true);
        shellPayload.setLoaderProfileName("missing-loader");
        ImportRequest request = importRequest(List.of(profilePayload), List.of(shellPayload));
        when(profileRepository.findByNameAndDeletedFalse("default")).thenReturn(Optional.empty());
        when(profileRepository.findByNameAndDeletedFalse("missing-loader")).thenReturn(Optional.empty());
        when(projectRepository.findByCodeAndDeletedFalse("MISSING")).thenReturn(Optional.empty());

        PreviewResponse preview = service.preview(request);

        assertFalse(preview.isValid());
        assertTrue(preview.getIssues().stream().anyMatch(issue -> "PROJECT_NOT_FOUND".equals(issue.getCode())));
        assertTrue(preview.getIssues().stream().anyMatch(issue -> "PROFILE_NOT_FOUND".equals(issue.getCode())));
        assertTrue(preview.getIssues().stream().anyMatch(issue ->
                issue.getMessage().contains("Profile password is required")));
    }

    @Test
    void shouldCreateShellAndProfileWithoutReencodingPasswordHash() {
        ProfilePayload profilePayload = profilePayload();
        ShellPayload shellPayload = shellPayload();
        shellPayload.setTags("tag-a");
        shellPayload.setRemark("migrated");
        when(profileRepository.findByNameAndDeletedFalse("default")).thenReturn(Optional.empty());
        when(shellRepository.findByNameAndUrlAndProjectIdIsNullAndDeletedFalse(
                "web", "http://localhost/shell")).thenReturn(Optional.empty());

        ImportResponse response = service.importShells(importRequest(
                List.of(profilePayload), List.of(shellPayload)));

        assertTrue(response.isSuccess());
        assertEquals(1, response.getCreatedProfiles());
        assertEquals(1, response.getCreatedShells());
        verify(profileRepository).save(argThat(profile ->
                "$2a$10$hash".equals(profile.getPassword()) && "default".equals(profile.getName())));
        verify(shellRepository).save(argThat(shell ->
                Objects.equals(100L, shell.getProfileId())
                        && "tag-a".equals(shell.getTags())
                        && "migrated".equals(shell.getRemark())
                        && ShellStatus.DISCONNECTED.equals(shell.getStatus())));
    }

    @Test
    void shouldMapShellToExistingProfileWhenProfilePayloadIsOmitted() {
        ProfileEntity existing = profile();
        existing.setId(100L);
        when(profileRepository.findByNameAndDeletedFalse("default")).thenReturn(Optional.of(existing));
        when(shellRepository.findByNameAndUrlAndProjectIdIsNullAndDeletedFalse(
                "web", "http://localhost/shell")).thenReturn(Optional.empty());

        ImportResponse response = service.importShells(importRequest(
                List.of(), List.of(shellPayload())));

        assertTrue(response.isSuccess());
        assertEquals(0, response.getCreatedProfiles());
        assertEquals(1, response.getCreatedShells());
        verify(shellRepository).save(argThat(shell -> Objects.equals(100L, shell.getProfileId())));
    }

    private Shell shell() {
        Shell shell = new Shell();
        shell.setId(1L);
        shell.setName("web");
        shell.setUrl("http://localhost/shell");
        shell.setStaging(false);
        shell.setLanguage(ShellLanguage.JAVA);
        shell.setProfileId(10L);
        shell.setProjectId(20L);
        shell.setTags("tag-a");
        shell.setRemark("source");
        Map<String, Object> clientConfig = new HashMap<>();
        clientConfig.put("clientCertificate", "certificate");
        clientConfig.put("clientCertificatePassword", "certificate-password");
        clientConfig.put("customHeaders", Map.of(
                "Authorization", "Bearer token",
                "X-Visible", "visible"));
        shell.setClientConfig(clientConfig);
        return shell;
    }

    private ProfileEntity profile() {
        ProfileEntity profile = new ProfileEntity();
        profile.setId(10L);
        profile.setName("default");
        profile.setProtocolType(ProtocolType.HTTP);
        profile.setPassword("$2a$10$hash");
        profile.setIdentifier(new IdentifierConfig(
                IdentifierLocation.HEADER, IdentifierOperator.EQUALS, "X-Key", "identifier-secret"));
        HttpProtocolConfig protocolConfig = new HttpProtocolConfig();
        protocolConfig.setRequestHeaders(new HashMap<>(Map.of(
                "Authorization", "Bearer profile-token",
                "X-Visible", "visible")));
        profile.setProtocolConfig(protocolConfig);
        return profile;
    }

    private Project project() {
        Project project = new Project();
        project.setId(20L);
        project.setCode("LAB");
        project.setName("Lab");
        return project;
    }

    private ProfilePayload profilePayload() {
        ProfilePayload payload = new ProfilePayload();
        payload.setName("default");
        payload.setProtocolType(ProtocolType.HTTP);
        payload.setPasswordHash("$2a$10$hash");
        payload.setProtocolConfig(new HttpProtocolConfig());
        return payload;
    }

    private ShellPayload shellPayload() {
        ShellPayload payload = new ShellPayload();
        payload.setName("web");
        payload.setUrl("http://localhost/shell");
        payload.setStaging(false);
        payload.setLanguage(ShellLanguage.JAVA);
        payload.setProfileName("default");
        return payload;
    }

    private ImportRequest importRequest(List<ProfilePayload> profiles, List<ShellPayload> shells) {
        ImportRequest request = new ImportRequest();
        request.setSchemaVersion(SCHEMA_VERSION);
        request.setProfiles(profiles);
        request.setShells(shells);
        request.setOptions(new ImportOptions());
        return request;
    }
}
