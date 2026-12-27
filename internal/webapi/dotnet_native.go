package webapi

import "net/http"

func (s *Server) handleDotNetNativeProbe(w http.ResponseWriter, r *http.Request) {
	siteActionHandler(1<<20, true, s.app.ProbeDotNetNative)(w, r)
}

func (s *Server) handleDotNetNativeShellcode(w http.ResponseWriter, r *http.Request) {
	siteActionHandler(maxJavaNativeHTTPBodyBytes, false, s.app.ExecuteDotNetNativeShellcode)(w, r)
}

func (s *Server) handleDotNetNativePE(w http.ResponseWriter, r *http.Request) {
	siteActionHandler(maxJavaNativeHTTPBodyBytes, false, s.app.ExecuteDotNetNativePE)(w, r)
}
