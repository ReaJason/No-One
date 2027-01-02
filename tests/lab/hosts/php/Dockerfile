FROM php:8.4-fpm-alpine

RUN ver="$(cut -d. -f1,2 /etc/alpine-release)" \
    && arch="$(apk --print-arch)" \
    && (wget -q -T 3 -O /dev/null "https://cdn.alpinelinux.org/v${ver}/main/${arch}/APKINDEX.tar.gz" 2>/dev/null \
        || printf "https://mirrors.aliyun.com/alpine/v%s/main\nhttps://mirrors.aliyun.com/alpine/v%s/community\n" "$ver" "$ver" > /etc/apk/repositories) \
    && apk upgrade --no-cache musl \
    && apk add --no-cache --virtual .build-deps $PHPIZE_DEPS libpq-dev \
    && apk add --no-cache libpq sqlite \
    && docker-php-ext-install -j"$(nproc)" mysqli pdo_mysql pgsql pdo_pgsql \
    && apk del .build-deps
