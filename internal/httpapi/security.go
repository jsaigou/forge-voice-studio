package httpapi

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

func (s *Server) guard(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		healthProbe := r.Method == http.MethodGet && r.URL.Path == "/api/health"
		if host := hostName(r.Host); !healthProbe && !s.hostAllowed(host) {
			writeErrCode(w, http.StatusMisdirectedRequest, "host_not_allowed",
				"Voice Studio does not serve the address "+host+". Add it to VOICE_STUDIO_ALLOWED_HOSTS and restart.")
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if !s.ownRequest(r) {
				writeErrCode(w, http.StatusForbidden, "cross_origin_refused", "Voice Studio refuses changes asked for by another site.")
				return
			}
		}
		h.ServeHTTP(w, r)
	})
}

func hostName(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
}

func (s *Server) hostAllowed(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || net.ParseIP(host) != nil {
		return true
	}
	for _, h := range s.cfg().AllowedHosts {
		if host == h {
			return true
		}
	}
	return false
}

func (s *Server) ownRequest(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		return site == "same-origin" || site == "none"
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	for _, h := range s.cfg().AllowedHosts {
		if hostName(u.Host) == h {
			return true
		}
	}
	return false
}
