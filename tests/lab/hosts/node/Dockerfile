FROM node:22-alpine

RUN ver="$(cut -d. -f1,2 /etc/alpine-release)" \
    && arch="$(apk --print-arch)" \
    && (wget -q -T 3 -O /dev/null "https://cdn.alpinelinux.org/v${ver}/main/${arch}/APKINDEX.tar.gz" 2>/dev/null \
        || printf "https://mirrors.aliyun.com/alpine/v%s/main\nhttps://mirrors.aliyun.com/alpine/v%s/community\n" "$ver" "$ver" > /etc/apk/repositories) \
    && apk add --no-cache sqlite postgresql-client mariadb-client
