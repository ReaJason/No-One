FROM ${SDK_IMAGE}
WORKDIR /opt/noone-dotnet
COPY Host.csproj /opt/noone-dotnet/host/Host.csproj
COPY Program.cs /opt/noone-dotnet/host/Program.cs
COPY Middleware.csproj /opt/noone-dotnet/middleware/Middleware.csproj
RUN sed -i "s|@TFM@|${TFM}|g" /opt/noone-dotnet/host/Host.csproj /opt/noone-dotnet/middleware/Middleware.csproj && \
    mkdir -p /opt/noone-dotnet/deploy /opt/noone-dotnet/middleware/src && \
    dotnet publish /opt/noone-dotnet/host/Host.csproj -c Release -o /opt/noone-dotnet/publish --nologo -v quiet
ENV NOONE_DEPLOY_DLL=/opt/noone-dotnet/deploy/NoOneMiddleware.dll
ENV DOTNET_CLI_TELEMETRY_OPTOUT=1
ENV DOTNET_NOLOGO=1
EXPOSE 8080
CMD ["dotnet", "/opt/noone-dotnet/publish/NoOneDotNetMatrixHost.dll"]
