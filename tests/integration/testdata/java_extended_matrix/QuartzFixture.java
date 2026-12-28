import org.quartz.Job;
import org.quartz.JobDataMap;
import org.quartz.JobDetail;
import org.quartz.JobExecutionContext;
import org.quartz.JobKey;
import org.quartz.Scheduler;
import org.quartz.impl.JobExecutionContextImpl;
import org.quartz.impl.SchedulerRepository;
import org.quartz.impl.StdSchedulerFactory;
import org.quartz.impl.matchers.GroupMatcher;
import org.quartz.impl.triggers.SimpleTriggerImpl;
import org.quartz.spi.TriggerFiredBundle;

import java.nio.charset.StandardCharsets;
import java.util.Base64;
import java.util.Date;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.Map;
import java.util.Set;

public final class QuartzFixture {
    private static final String GATE_HEADER = "X-NoOne-Gate";

    public static void main(String[] args) throws Exception {
        final Scheduler scheduler = StdSchedulerFactory.getDefaultScheduler();
        scheduler.start();
        MatrixHttp.start(new MatrixHttp.Handler() {
            @Override
            public byte[] handle(String path, Map<String, String> headers, byte[] body) throws Exception {
                if ("/business".equals(path)) {
                    return "{\"business_ok\":true}".getBytes(StandardCharsets.UTF_8);
                }
                if ("/verify".equals(path)) {
                    Map<String, Object> data = new LinkedHashMap<String, Object>();
                    data.put(GATE_HEADER, "not-matched");
                    data.put("payload", Base64.getEncoder().encodeToString("verify".getBytes(StandardCharsets.UTF_8)));
                    Object result = executeInjectedJob(scheduler, data);
                    if (result != null) {
                        throw new IllegalStateException("Quartz shell handled unmatched invocation");
                    }
                    return "{\"business_ok\":true}".getBytes(StandardCharsets.UTF_8);
                }
                if ("/wire".equals(path)) {
                    Map<String, Object> data = new LinkedHashMap<String, Object>();
                    for (Map.Entry<String, String> entry : headers.entrySet()) {
                        data.put(entry.getKey(), entry.getValue());
                    }
                    data.put("payload", Base64.getEncoder().encodeToString(body));
                    Object result = executeInjectedJob(scheduler, data);
                    if (result == null) {
                        throw new IllegalStateException("Quartz shell did not handle matched invocation");
                    }
                    return Base64.getDecoder().decode(String.valueOf(result));
                }
                return null;
            }
        });
    }

    private static Object executeInjectedJob(Scheduler scheduler, Map<String, Object> data) throws Exception {
        Set<JobKey> keys = new LinkedHashSet<JobKey>();
        for (String group : scheduler.getJobGroupNames()) {
            keys.addAll(scheduler.getJobKeys(GroupMatcher.groupEquals(group)));
        }
        for (JobKey key : keys) {
            JobDetail detail = scheduler.getJobDetail(key);
            if (detail == null || detail.getJobClass().getName().startsWith("org.quartz.")) {
                continue;
            }
            Object instance = detail.getJobClass().getDeclaredConstructor().newInstance();
            if (!(instance instanceof Job)) {
                throw new IllegalStateException("Injected Quartz job does not implement Job");
            }
            JobDataMap map = new JobDataMap();
            map.putAll(data);
            SimpleTriggerImpl trigger = new SimpleTriggerImpl();
            trigger.setName("noone-matrix-trigger");
            trigger.setJobDataMap(map);
            TriggerFiredBundle bundle = new TriggerFiredBundle(
                    detail, trigger, null, false, new Date(), new Date(), null, null);
            JobExecutionContext context = new JobExecutionContextImpl(scheduler, bundle, (Job) instance);
            ((Job) instance).execute(context);
            if (context.getResult() != null) {
                return context.getResult();
            }
        }
        return null;
    }
}
