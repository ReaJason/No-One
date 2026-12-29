package com.noone.javagen;

import com.noone.javagen.adapter.NoOneAgentAdapter;
import com.noone.javagen.adapter.NoOneFilterAdapter;
import com.noone.javagen.adapter.NoOneJettyCustomizerAdapter;
import com.noone.javagen.adapter.NoOneJettyHandlerAdapter;
import com.noone.javagen.adapter.NoOneListenerAdapter;
import com.noone.javagen.adapter.NoOneRawWebSocketAdapter;
import com.noone.javagen.adapter.NoOneServletAdapter;
import com.noone.javagen.adapter.NoOneSpringControllerAdapter;
import com.noone.javagen.adapter.NoOneSpringInterceptorAdapter;
import com.noone.javagen.adapter.NoOneSpringWebFluxHandlerFunctionAdapter;
import com.noone.javagen.adapter.NoOneSpringWebFluxHandlerMethodAdapter;
import com.noone.javagen.adapter.NoOneSpringWebFluxNettyHandlerAdapter;
import com.noone.javagen.adapter.NoOneSpringWebFluxWebFilterAdapter;
import com.noone.javagen.adapter.NoOneUpgradeAdapter;
import com.noone.javagen.adapter.NoOneValveAdapter;
import com.noone.javagen.adapter.NoOneWebSocketAdapter;
import com.reajason.javaweb.ShellGenerator;
import com.reajason.javaweb.memshell.ShellType;
import com.reajason.javaweb.memshell.config.ShellToolConfig;
import com.reajason.javaweb.memshell.server.ToolMapping;
import com.reajason.javaweb.memshell.spi.ShellToolMeta;
import com.reajason.javaweb.memshell.spi.ShellToolProvider;

@ShellToolMeta(name = "NoOne", order = 1)
public class NoOneConnectorToolProvider implements ShellToolProvider {

    @Override
    public ToolMapping getToolMapping() {
        return ToolMapping.builder()
                .addShellClass(ShellType.FILTER, NoOneFilterAdapter.class.getName())
                .addShellClass(ShellType.JAKARTA_FILTER, NoOneFilterAdapter.class.getName())
                .addShellClass(ShellType.VALVE, NoOneValveAdapter.class.getName())
                .addShellClass(ShellType.JAKARTA_VALVE, NoOneValveAdapter.class.getName())
                .addShellClass(ShellType.LISTENER, NoOneListenerAdapter.class.getName())
                .addShellClass(ShellType.JAKARTA_LISTENER, NoOneListenerAdapter.class.getName())
                .addShellClass(ShellType.SERVLET, NoOneServletAdapter.class.getName())
                .addShellClass(ShellType.JAKARTA_SERVLET, NoOneServletAdapter.class.getName())
                .addShellClass(ShellType.SPRING_WEBMVC_INTERCEPTOR, NoOneSpringInterceptorAdapter.class.getName())
                .addShellClass(ShellType.SPRING_WEBMVC_JAKARTA_INTERCEPTOR, NoOneSpringInterceptorAdapter.class.getName())
                .addShellClass(ShellType.SPRING_WEBMVC_CONTROLLER_HANDLER, NoOneSpringControllerAdapter.class.getName())
                .addShellClass(ShellType.SPRING_WEBMVC_JAKARTA_CONTROLLER_HANDLER, NoOneSpringControllerAdapter.class.getName())
                .addShellClass(ShellType.SPRING_WEBFLUX_WEB_FILTER, NoOneSpringWebFluxWebFilterAdapter.class.getName())
                .addShellClass(ShellType.SPRING_WEBFLUX_HANDLER_METHOD, NoOneSpringWebFluxHandlerMethodAdapter.class.getName())
                .addShellClass(ShellType.SPRING_WEBFLUX_HANDLER_FUNCTION, NoOneSpringWebFluxHandlerFunctionAdapter.class.getName())
                .addShellClass(ShellType.NETTY_HANDLER, NoOneSpringWebFluxNettyHandlerAdapter.class.getName())
                .addShellClass(ShellType.CUSTOMIZER, NoOneJettyCustomizerAdapter.class.getName())
                .addShellClass(ShellType.AGENT_FILTER_CHAIN, NoOneAgentAdapter.class.getName())
                .addShellClass(ShellType.CATALINA_AGENT_CONTEXT_VALVE, NoOneAgentAdapter.class.getName())
                .addShellClass(ShellType.JETTY_AGENT_HANDLER, NoOneAgentAdapter.class.getName())
                .addShellClass(ShellType.UNDERTOW_AGENT_SERVLET_HANDLER, NoOneAgentAdapter.class.getName())
                .addShellClass(ShellType.SPRING_WEBMVC_AGENT_FRAMEWORK_SERVLET, NoOneAgentAdapter.class.getName())
                .addShellClass(ShellType.RAW_WEBSOCKET, NoOneRawWebSocketAdapter.class.getName())
                .addShellClass(ShellType.JAKARTA_RAW_WEBSOCKET, NoOneRawWebSocketAdapter.class.getName())
                .addShellClass(ShellType.WEBSOCKET, NoOneWebSocketAdapter.class.getName())
                .addShellClass(ShellType.JAKARTA_WEBSOCKET, NoOneWebSocketAdapter.class.getName())
                .addShellClass(ShellType.WEBLOGIC_AGENT_SERVLET_CONTEXT, NoOneAgentAdapter.class.getName())
                .addShellClass(ShellType.WAS_AGENT_FILTER_MANAGER, NoOneAgentAdapter.class.getName())
                .addShellClass(ShellType.UPGRADE, NoOneUpgradeAdapter.class.getName())
                .addShellClass(ShellType.PROXY_VALVE, NoOneValveAdapter.class.getName())
                .addShellClass(ShellType.JAKARTA_PROXY_VALVE, NoOneValveAdapter.class.getName())
                .addShellClass(ShellType.HANDLER, NoOneJettyHandlerAdapter.class.getName())
                .addShellClass(ShellType.JAKARTA_HANDLER, NoOneJettyHandlerAdapter.class.getName())
                .addShellClass(com.noone.javagen.injector.ExtendedServers.SHELL_DUBBO_FILTER, com.noone.javagen.adapter.NoOneDubboFilterAdapter.class.getName())
                .addShellClass(com.noone.javagen.injector.ExtendedServers.SHELL_TRIPLE_SERVICE, com.noone.javagen.adapter.NoOneDubboTripleAdapter.class.getName())
                .addShellClass(com.noone.javagen.injector.ExtendedServers.SHELL_DUBBO_EXPORTER, com.noone.javagen.adapter.NoOneDubboFilterAdapter.class.getName())
                .addShellClass(com.noone.javagen.injector.ExtendedServers.SHELL_DUBBO_SERVICE, com.noone.javagen.adapter.NoOneDubboServiceAdapter.class.getName())
                .addShellClass(com.noone.javagen.injector.ExtendedServers.SHELL_GRPC_INTERCEPTOR, com.noone.javagen.adapter.NoOneGrpcAdapter.class.getName())
                .addShellClass(com.noone.javagen.injector.ExtendedServers.SHELL_GRPC_SERVICE, com.noone.javagen.adapter.NoOneGrpcAdapter.class.getName())
                .addShellClass(com.noone.javagen.injector.ExtendedServers.SHELL_SCG_GLOBAL_FILTER, com.noone.javagen.adapter.NoOneScgFilterAdapter.class.getName())
                .addShellClass(com.noone.javagen.injector.ExtendedServers.SHELL_XXLJOB_HANDLER, com.noone.javagen.adapter.NoOneXxlJobHandlerAdapter.class.getName())
                .addShellClass(com.noone.javagen.injector.ExtendedServers.SHELL_QUARTZ_JOB, com.noone.javagen.adapter.NoOneQuartzJobAdapter.class.getName())
                .build();
    }

    @Override
    public Class<? extends ShellToolConfig> getConfigClass() {
        return NoOneConnectorToolConfig.class;
    }

    @Override
    public Class<? extends ShellGenerator> getGeneratorClass() {
        return NoOneConnectorGenerator.class;
    }
}
