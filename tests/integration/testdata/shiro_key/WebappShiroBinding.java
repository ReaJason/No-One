package fixture.webapp;

import @SERVLET_API@.ServletContextEvent;
import @SERVLET_API@.ServletContextListener;
import org.apache.shiro.SecurityUtils;
import org.apache.shiro.mgt.DefaultSecurityManager;
import org.apache.shiro.web.mgt.CookieRememberMeManager;
import org.apache.shiro.web.mgt.DefaultWebSecurityManager;

public final class WebappShiroBinding implements ServletContextListener {

    public void contextInitialized(ServletContextEvent event) {
        DefaultWebSecurityManager securityManager = new DefaultWebSecurityManager();
        CookieRememberMeManager rememberMeManager = new CookieRememberMeManager();
        byte[] initialKey = new byte[16];
        for (int i = 0; i < initialKey.length; i++) {
            initialKey[i] = (byte) (0x10 + i);
        }
        rememberMeManager.setEncryptionCipherKey((byte[]) initialKey.clone());
        rememberMeManager.setDecryptionCipherKey((byte[]) initialKey.clone());
        securityManager.setRememberMeManager(rememberMeManager);
        SecurityUtils.setSecurityManager(securityManager);
    }

    public void contextDestroyed(ServletContextEvent event) {
    }
}
