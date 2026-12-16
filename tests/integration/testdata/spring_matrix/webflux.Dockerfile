FROM ${MAVEN_IMAGE} AS build
ARG BOOT_VERSION=${RUNTIME_VERSION}
ARG FRAMEWORK_VERSION=${SPRING_VERSION}
ARG REACTOR_NETTY_VERSION=${REACTOR_NETTY_VERSION}
ARG REACTOR_NETTY_GROUP=${REACTOR_NETTY_GROUP}
ARG REACTOR_NETTY_ARTIFACT=${REACTOR_NETTY_ARTIFACT}
ARG JAVA_RELEASE=${JAVA_RELEASE}
WORKDIR /opt/noone-spring
COPY SpringWebFluxPom.xml /opt/noone-spring/pom.xml
COPY maven-settings.xml /opt/noone-spring/settings.xml
RUN sed -i "s|@BOOT_VERSION@|${BOOT_VERSION}|g;s|@FRAMEWORK_VERSION@|${FRAMEWORK_VERSION}|g;s|@REACTOR_NETTY_GROUP@|${REACTOR_NETTY_GROUP}|g;s|@REACTOR_NETTY_ARTIFACT@|${REACTOR_NETTY_ARTIFACT}|g;s|@REACTOR_NETTY_VERSION@|${REACTOR_NETTY_VERSION}|g;s|@JAVA_RELEASE@|${JAVA_RELEASE}|g" /opt/noone-spring/pom.xml && \
    for attempt in 1 2 3 4 5; do \
      mvn --batch-mode --no-transfer-progress --settings /opt/noone-spring/settings.xml -Daether.connector.basic.threads=2 -Daether.connector.connectTimeout=10000 -Daether.connector.requestTimeout=20000 -Daether.connector.http.retryHandler.count=3 -Daether.connector.http.retryHandler.requestSentEnabled=true -Daether.connector.smartChecksums=false -Daether.persistedChecksums=false -Dhttp.keepAlive=false -Dmaven.wagon.http.pool=false dependency:go-offline && break; \
      test "${attempt}" = 5 && exit 1; \
    done
COPY SpringWebFluxFixture.java /opt/noone-spring/src/main/java/SpringWebFluxFixture.java
RUN mvn --batch-mode --no-transfer-progress --settings /opt/noone-spring/settings.xml -Daether.connector.basic.threads=2 -Daether.connector.connectTimeout=10000 -Daether.connector.requestTimeout=20000 -Daether.connector.http.retryHandler.count=3 -Daether.connector.http.retryHandler.requestSentEnabled=true -Daether.connector.smartChecksums=false -Daether.persistedChecksums=false -Dhttp.keepAlive=false -Dmaven.wagon.http.pool=false package
FROM ${BASE_IMAGE}
COPY --from=build /opt/noone-spring/target/spring-webflux-fixture-1.jar /opt/noone-spring/app.jar
EXPOSE 8080
CMD ["java", "-jar", "/opt/noone-spring/app.jar"]
