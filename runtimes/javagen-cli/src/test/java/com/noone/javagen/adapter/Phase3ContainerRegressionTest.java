package com.noone.javagen.adapter;

import org.apache.catalina.startup.Tomcat;
import org.junit.jupiter.api.Test;
import org.quartz.Job;
import org.quartz.JobBuilder;
import org.quartz.JobDetail;
import org.quartz.JobExecutionContext;
import org.quartz.Scheduler;
import org.quartz.Trigger;
import org.quartz.TriggerBuilder;
import org.quartz.TriggerListener;
import org.quartz.impl.StdSchedulerFactory;

import javax.tools.JavaCompiler;
import javax.tools.ToolProvider;
import java.io.IOException;
import java.lang.reflect.Proxy;
import java.net.URL;
import java.net.URLClassLoader;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.util.Date;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

class Phase3ContainerRegressionTest {

    public static class JobAlpha implements Job {
        @Override
        public void execute(JobExecutionContext context) {
        }
    }

    public static class JobBeta implements Job {
        @Override
        public void execute(JobExecutionContext context) {
        }
    }

    private static Map<String, Object> invokePlugin(String pluginName, Map<String, Object> args) throws Exception {
        Path pluginFile = Paths.get("..", "plugins", "java_container", "java", pluginName + ".java").normalize();
        if (!Files.exists(pluginFile)) {
            pluginFile = Paths.get("runtimes", "plugins", "java_container", "java", pluginName + ".java").normalize();
        }
        Path tmpDir = Files.createTempDirectory("p3-plugin-reg-");
        try {
            JavaCompiler compiler = ToolProvider.getSystemJavaCompiler();
            int rc = compiler.run(null, null, null, "--release", "8", "-d", tmpDir.toString(), pluginFile.toString());
            assertEquals(0, rc, "Failed compiling " + pluginName);
            try (URLClassLoader loader = new URLClassLoader(new URL[]{tmpDir.toUri().toURL()},
                    Thread.currentThread().getContextClassLoader())) {
                Object plugin = loader.loadClass(pluginName).getConstructor().newInstance();
                Map<String, Object> out = new LinkedHashMap<>();
                assertTrue(plugin.equals(new Object[]{"exec", args, out}));
                return out;
            }
        } finally {
            Files.walk(tmpDir).sorted((a, b) -> b.compareTo(a)).forEach(p -> {
                try { Files.deleteIfExists(p); } catch (IOException ignored) {}
            });
        }
    }

    @Test
    void tomcatExtAndJettyExtHandleEmptyOrUnmatchedRemoveIdempotently() throws Exception {
        Tomcat tomcat = new Tomcat();
        Path baseDir = Files.createTempDirectory("tc-reg-");
        tomcat.setBaseDir(baseDir.toString());
        tomcat.setPort(0);
        tomcat.getConnector();
        org.apache.catalina.Context ctx = tomcat.addContext("", baseDir.toString());
        Tomcat.addServlet(ctx, "default", new javax.servlet.http.HttpServlet() {});
        ctx.addServletMappingDecoded("/", "default");
        tomcat.start();
        try {
            Thread.currentThread().setContextClassLoader(ctx.getLoader().getClassLoader());
            Map<String, Object> rmMissing = invokePlugin("TomcatExtContainerPlugin",
                    Map.of("action", "remove", "type", "upgrade", "name", "NonExistentUpgrade"));
            assertEquals("0", rmMissing.get("ok"));
            assertEquals("component_not_found", rmMissing.get("error_code"));
        } finally {
            Thread.currentThread().setContextClassLoader(Phase3ContainerRegressionTest.class.getClassLoader());
            tomcat.stop();
            tomcat.destroy();
            Files.walk(baseDir).sorted((a, b) -> b.compareTo(a)).forEach(p -> {
                try { Files.deleteIfExists(p); } catch (IOException ignored) {}
            });
        }
    }

    @Test
    void quartzRemovalMustNotDeleteTriggerListenersBelongingToOtherJobs() throws Exception {
        Scheduler sched = StdSchedulerFactory.getDefaultScheduler();
        sched.start();
        try {
            JobDetail jobA = JobBuilder.newJob(JobAlpha.class).withIdentity("jobAlpha", "G1").build();
            JobDetail jobB = JobBuilder.newJob(JobBeta.class).withIdentity("jobBeta", "G1").build();
            Trigger trigA = TriggerBuilder.newTrigger().withIdentity("trigAlpha", "G1")
                    .startAt(new Date(System.currentTimeMillis() + 600_000L)).build();
            Trigger trigB = TriggerBuilder.newTrigger().withIdentity("trigBeta", "G1")
                    .startAt(new Date(System.currentTimeMillis() + 600_000L)).build();
            sched.scheduleJob(jobA, trigA);
            sched.scheduleJob(jobB, trigB);

            TriggerListener proxyListenerForB = (TriggerListener) Proxy.newProxyInstance(
                    Phase3ContainerRegressionTest.class.getClassLoader(),
                    new Class[]{TriggerListener.class},
                    (proxy, method, mArgs) -> {
                        if ("getName".equals(method.getName())) return "listenerForJobBeta";
                        if ("vetoJobExecution".equals(method.getName())) return Boolean.FALSE;
                        return null;
                    }
            );
            sched.getListenerManager().addTriggerListener(proxyListenerForB);
            assertEquals(1, sched.getListenerManager().getTriggerListeners().size());

            // Remove only jobAlpha
            Map<String, Object> rm1 = invokePlugin("JavaSchedulerContainerPlugin",
                    Map.of("action", "remove", "type", "quartz_job", "name", "jobAlpha"));
            assertEquals("1", rm1.get("ok"));

            // Idempotent second remove of jobAlpha must return component_not_found
            Map<String, Object> rm2 = invokePlugin("JavaSchedulerContainerPlugin",
                    Map.of("action", "remove", "type", "quartz_job", "name", "jobAlpha"));
            assertEquals("0", rm2.get("ok"));
            assertEquals("component_not_found", rm2.get("error_code"));

            // Unrelated Proxy TriggerListener for jobBeta MUST remain intact
            assertEquals(1, sched.getListenerManager().getTriggerListeners().size(),
                    "Removing jobAlpha must not collaterally remove TriggerListeners belonging to other jobs");
            assertFalse(sched.checkExists(jobA.getKey()));
            assertTrue(sched.checkExists(jobB.getKey()));
        } finally {
            sched.shutdown(true);
        }
    }

    @Test
    void xxlJobConcurrentListAndRemoveIsThreadSafe() throws Exception {
        for (int i = 0; i < 8; i++) {
            com.xxl.job.core.executor.XxlJobExecutor.registJobHandler("conc_job_" + i,
                    new com.xxl.job.core.handler.IJobHandler() {
                        @Override
                        public void execute() {
                        }
                    });
        }
        ExecutorService pool = Executors.newFixedThreadPool(4);
        CountDownLatch latch = new CountDownLatch(1);
        AtomicInteger failures = new AtomicInteger(0);
        java.util.List<Future<?>> futures = new java.util.ArrayList<>();
        for (int i = 0; i < 8; i++) {
            final int idx = i;
            futures.add(pool.submit(() -> {
                try {
                    latch.await();
                    Map<String, Object> lOut = invokePlugin("JavaSchedulerContainerPlugin", Map.of("action", "list"));
                    if (!"1".equals(lOut.get("ok"))) failures.incrementAndGet();
                    Map<String, Object> rOut = invokePlugin("JavaSchedulerContainerPlugin",
                            Map.of("action", "remove", "type", "xxljob_job_handler", "name", "conc_job_" + idx));
                    if (!"1".equals(rOut.get("ok"))) failures.incrementAndGet();
                } catch (Throwable t) {
                    failures.incrementAndGet();
                }
            }));
        }
        latch.countDown();
        for (Future<?> f : futures) {
            f.get();
        }
        pool.shutdown();
        assertEquals(0, failures.get());
    }
}
