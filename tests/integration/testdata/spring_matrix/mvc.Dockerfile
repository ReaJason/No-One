FROM ${MAVEN_IMAGE} AS build
ARG SPRING_VERSION=${SPRING_VERSION}
ARG TOMCAT_VERSION=${TOMCAT_VERSION}
ARG JAVA_RELEASE=${JAVA_RELEASE}
WORKDIR /opt/noone-spring
COPY SpringMvcPom.xml /opt/noone-spring/pom.xml
COPY maven-settings.xml /opt/noone-spring/settings.xml
RUN sed -i "s|@SPRING_VERSION@|${SPRING_VERSION}|g;s|@TOMCAT_VERSION@|${TOMCAT_VERSION}|g;s|@JAVA_RELEASE@|${JAVA_RELEASE}|g" /opt/noone-spring/pom.xml
COPY SpringMvcFixture.java /opt/noone-spring/src/main/java/SpringMvcFixture.java
RUN --mount=type=cache,target=/root/.m2,sharing=shared \
    for attempt in 1 2 3 4 5; do \
      mvn --batch-mode --no-transfer-progress --settings /opt/noone-spring/settings.xml -Dmaven.test.skip=true -Daether.connector.basic.threads=8 -Daether.connector.connectTimeout=10000 -Daether.connector.requestTimeout=20000 -Daether.connector.http.retryHandler.count=3 -Daether.connector.http.retryHandler.requestSentEnabled=true -Daether.connector.smartChecksums=false -Daether.persistedChecksums=false -Daether.syncContext.named.factory=file-lock -Daether.syncContext.named.nameMapper=file-gav -Daether.syncContext.named.time=120 package && break; \
      test "${attempt}" = 5 && exit 1; \
    done
FROM ${BASE_IMAGE}
COPY --from=build /opt/noone-spring/target/spring-mvc-fixture-1.jar /opt/noone-spring/app.jar
EXPOSE 8080
CMD ["java", "-jar", "/opt/noone-spring/app.jar"]
