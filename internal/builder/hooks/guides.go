package hooks

import "fmt"

func javaJSPGuides() (deployGuide, rollbackGuide string) {
	return javaPageGuides("Java", "noone.jsp")
}

func javaJSPXGuides() (deployGuide, rollbackGuide string) {
	return javaPageGuides("Java JSPX", "noone.jspx")
}

func javaPageGuides(title, filename string) (deployGuide, rollbackGuide string) {
	deployGuide = fmt.Sprintf(`### %s (Tomcat 9 / Tomcat 10) Deployment Guide
1. Copy the generated `+"`%s`"+` into the target web application root (e.g., `+"`$CATALINA_BASE/webapps/ROOT/%s`"+`).
2. No host environment variables are required (the site PSK is safely inlined), and no Tomcat restart is needed.
3. Enter the endpoint URL in NoOne (e.g., `+"`http://<host>:8080/%s`"+` or `+"`https://<host>/%s`"+`), click "Test Connection" to verify the handshake, then click "Add Site" (or "Save & Enter Site" after the test succeeds).
4. When rotating keys, overwrite the old file with the newly generated `+"`%s`"+` to take effect immediately.`, title, filename, filename, filename, filename, filename)

	rollbackGuide = fmt.Sprintf(`### %s Rollback Guide
1. Delete the deployed `+"`%s`"+` file (e.g., `+"`rm -f $CATALINA_BASE/webapps/ROOT/%s`"+`).
2. Tomcat will immediately stop serving the endpoint while existing application pages (such as `+"`index.jsp`"+`) remain completely unaffected.`, title, filename, filename)
	return deployGuide, rollbackGuide
}
