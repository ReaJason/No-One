import org.springframework.boot.SpringApplication;
import org.springframework.boot.autoconfigure.SpringBootApplication;
import org.springframework.context.annotation.Bean;
import org.springframework.http.HttpStatus;
import org.springframework.http.MediaType;
import org.springframework.web.reactive.function.server.RouterFunction;
import org.springframework.web.reactive.function.server.RouterFunctions;
import org.springframework.web.reactive.function.server.RequestPredicates;
import org.springframework.web.reactive.function.server.ServerResponse;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RestController;
import reactor.core.publisher.Mono;

import java.nio.file.Files;
import java.nio.file.Paths;

@SpringBootApplication(scanBasePackages = "noone.spring.fixture")
@RestController
public class SpringWebFluxFixture {
    public static void main(String[] args) {
        SpringApplication.run(SpringWebFluxFixture.class, args);
    }

    @Bean
    public RouterFunction<ServerResponse> businessRoute() {
        return RouterFunctions.route(RequestPredicates.GET("/business"), request -> ServerResponse.ok()
                .contentType(MediaType.APPLICATION_JSON)
                .body(Mono.just("{\"business_ok\":true}"), String.class));
    }

    @Bean
    public RouterFunction<ServerResponse> injectRoute() {
        return RouterFunctions.route(RequestPredicates.GET("/inject"), request -> {
            try {
                final byte[] bytes = Files.readAllBytes(Paths.get("/tmp/noone-spring-injector.class"));
                Class<?> type = new ClassLoader(Thread.currentThread().getContextClassLoader()) {
                    Class<?> define() { return defineClass(null, bytes, 0, bytes.length); }
                }.define();
                Object injector = type.getDeclaredConstructor().newInstance();
                return ServerResponse.ok().body(Mono.just(String.valueOf(injector)), String.class);
            } catch (Throwable error) {
                error.printStackTrace();
                return ServerResponse.status(HttpStatus.INTERNAL_SERVER_ERROR).body(Mono.just(error.toString()), String.class);
            }
        });
    }

    @PostMapping("/business")
    public Mono<String> businessPost() {
        return Mono.just("{\"business_ok\":true}");
    }
}
