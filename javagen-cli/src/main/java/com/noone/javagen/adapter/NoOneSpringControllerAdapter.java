package com.noone.javagen.adapter;

import org.springframework.web.servlet.ModelAndView;
import org.springframework.web.servlet.mvc.Controller;

import javax.servlet.http.HttpServletRequest;
import javax.servlet.http.HttpServletResponse;

public class NoOneSpringControllerAdapter extends NoOneAdapterBase implements Controller {

    @Override
    protected boolean standaloneEntry() { return true; }

    public NoOneSpringControllerAdapter() {
        super();
    }

    @Override
    public ModelAndView handleRequest(HttpServletRequest req, HttpServletResponse resp) throws Exception {
        if (!matchesTraffic(req)) {
            writeFallbackResponse(resp);
            return null;
        }
        handleNnep(req, resp);
        return null;
    }
}
