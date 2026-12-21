package fixture.webapp;

import @SERVLET_API@.http.HttpServlet;
import @SERVLET_API@.http.HttpServletRequest;
import @SERVLET_API@.http.HttpServletResponse;
import org.apache.shiro.SecurityUtils;
import org.apache.shiro.mgt.AbstractRememberMeManager;
import org.apache.shiro.mgt.DefaultSecurityManager;
import org.apache.shiro.mgt.RememberMeManager;
import org.apache.shiro.web.mgt.CookieRememberMeManager;
import java.io.IOException;
import java.io.PrintWriter;

public final class WebappKeyServlet extends HttpServlet {

    protected void doGet(HttpServletRequest request, HttpServletResponse response) throws IOException {
        response.setContentType("text/plain;charset=UTF-8");
        PrintWriter writer = response.getWriter();
        try {
            Object securityManager = SecurityUtils.getSecurityManager();
            if (!(securityManager instanceof DefaultSecurityManager)) {
                throw new IllegalStateException("SecurityUtils has no DefaultSecurityManager");
            }
            RememberMeManager rememberMeManager =
                ((DefaultSecurityManager) securityManager).getRememberMeManager();
            if (!(rememberMeManager instanceof CookieRememberMeManager)) {
                throw new IllegalStateException("SecurityManager has no CookieRememberMeManager");
            }
            AbstractRememberMeManager cipherManager = (AbstractRememberMeManager) rememberMeManager;
            writer.println(rememberMeManager.getClass().getName());
            writer.println(securityManager.getClass().getName());
            writer.println(rememberMeManager.getClass().getClassLoader().getClass().getName());
            writer.println(hex(cipherManager.getEncryptionCipherKey()));
            writer.println(hex(cipherManager.getDecryptionCipherKey()));
        } catch (Throwable failure) {
            response.setStatus(500);
            failure.printStackTrace(writer);
        }
    }

    private static String hex(byte[] data) {
        char[] digits = "0123456789abcdef".toCharArray();
        StringBuilder result = new StringBuilder(data.length * 2);
        for (int i = 0; i < data.length; i++) {
            int value = data[i] & 0xff;
            result.append(digits[value >>> 4]).append(digits[value & 0x0f]);
        }
        return result.toString();
    }
}
