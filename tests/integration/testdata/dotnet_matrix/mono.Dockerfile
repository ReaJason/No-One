FROM ${MONO_IMAGE}
WORKDIR /opt/noone-mono
COPY MonoAshxMatrixHost.cs /opt/noone-mono/MonoAshxMatrixHost.cs
RUN mkdir -p /opt/noone-mono/deploy /opt/noone-mono/src && \
    mcs -langversion:3 -r:System.Web.dll -out:/opt/noone-mono/MonoAshxMatrixHost.exe /opt/noone-mono/MonoAshxMatrixHost.cs
EXPOSE 8080
CMD ["mono", "/opt/noone-mono/MonoAshxMatrixHost.exe", "/opt/noone-mono"]
