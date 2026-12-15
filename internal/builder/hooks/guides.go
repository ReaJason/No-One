package hooks

func javaJSPGuides() (deployGuide, rollbackGuide string) {
	deployGuide = `### Java (Tomcat 9 / Tomcat 10) Deployment Guide
1. Copy the generated ` + "`noone.jsp`" + ` into the target web application root (e.g., ` + "`$CATALINA_BASE/webapps/ROOT/noone.jsp`" + `).
2. No host environment variables are required (the site PSK is safely inlined), and no Tomcat restart is needed.
3. Enter the endpoint URL in NoOne Control (e.g., ` + "`http://<host>:8080/noone.jsp`" + ` or ` + "`https://<host>/noone.jsp`" + `) and click "Test Connection" or "Save & Enter Site".
4. When rotating keys, overwrite the old file with the newly generated ` + "`noone.jsp`" + ` to take effect immediately.`

	rollbackGuide = `### Java Rollback Guide
1. Delete the deployed ` + "`noone.jsp`" + ` file (e.g., ` + "`rm -f $CATALINA_BASE/webapps/ROOT/noone.jsp`" + `).
2. Tomcat will immediately stop serving the endpoint while existing application pages (such as ` + "`index.jsp`" + `) remain completely unaffected.`
	return deployGuide, rollbackGuide
}
