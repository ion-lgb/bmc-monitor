package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/ion-lgb/bmc-monitor/internal/model"
)

const sessionCookieName = "bmc_session"

type principalCtxKey struct{}

// Principal 描述当前请求的已认证身份（本地用户或只读大屏 Share Token）。
type Principal struct {
	UserID       uuid.UUID
	Username     string
	Role         string // admin / operator / viewer
	IsShare      bool
	ShareName    string
	ScopedSiteID *uuid.UUID
}

func currentPrincipal(r *http.Request) *Principal {
	p, _ := r.Context().Value(principalCtxKey{}).(*Principal)
	return p
}

func actorName(r *http.Request) string {
	if p := currentPrincipal(r); p != nil {
		return p.Username
	}
	return "anonymous"
}

func roleLevel(role string) int {
	switch role {
	case model.RoleAdmin:
		return 3
	case model.RoleOperator:
		return 2
	case model.RoleViewer:
		return 1
	default:
		return 0
	}
}

func (s *Server) resolvePrincipal(r *http.Request) (*Principal, error) {
	// 1) 优先检查会话 Cookie 或 Authorization Bearer
	rawToken := ""
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		rawToken = c.Value
	} else if authz := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(authz, "Bearer ") {
		rawToken = strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
	}

	if rawToken != "" && s.tokens != nil {
		claims, err := s.tokens.Verify(rawToken)
		if err != nil {
			return nil, err
		}
		return &Principal{
			UserID:   claims.UserID,
			Username: claims.Username,
			Role:     claims.Role,
		}, nil
	}

	// 2) 检查只读大屏分享令牌（Header 或 Query）
	shareRaw := strings.TrimSpace(r.Header.Get("X-Share-Token"))
	if shareRaw == "" {
		shareRaw = strings.TrimSpace(r.URL.Query().Get("share_token"))
	}
	if shareRaw != "" {
		st, err := s.store.ValidateShareToken(r.Context(), shareRaw)
		if err != nil {
			return nil, err
		}
		return &Principal{
			Username:     "share:" + st.Name,
			Role:         model.RoleViewer,
			IsShare:      true,
			ShareName:    st.Name,
			ScopedSiteID: st.SiteID,
		}, nil
	}

	return nil, nil
}

// requireAuth 包装需要登录与 RBAC 校验的路由。
// allowShare 为 true 时允许只读大屏 Share Token 访问（且仅限 viewer 级只读数据接口）。
func (s *Server) requireAuth(minRole string, allowShare bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := s.resolvePrincipal(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, err.Error())
			return
		}
		if p == nil {
			writeError(w, http.StatusUnauthorized, "请先登录")
			return
		}
		if p.IsShare && !allowShare {
			writeError(w, http.StatusForbidden, "只读分享链接无权访问此接口")
			return
		}
		if roleLevel(p.Role) < roleLevel(minRole) {
			writeError(w, http.StatusForbidden, "权限不足，需要 "+minRole+" 或更高角色")
			return
		}
		ctx := context.WithValue(r.Context(), principalCtxKey{}, p)
		next(w, r.WithContext(ctx))
	}
}

// effectiveSiteID 若当前为限定机房的只读分享令牌，则强制锁定其 site_id，防止越权查看其他机房。
func effectiveSiteID(r *http.Request, requested *uuid.UUID) *uuid.UUID {
	if p := currentPrincipal(r); p != nil && p.IsShare && p.ScopedSiteID != nil {
		return p.ScopedSiteID
	}
	return requested
}

// --------------------------------------------------------------------------
// 登录 / 登出 / 当前身份
// --------------------------------------------------------------------------

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求体 JSON 非法")
		return
	}
	user, err := s.store.AuthenticateUser(r.Context(), body.Username, body.Password)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	tok, exp, err := s.tokens.Issue(user.ID, user.Username, user.Role)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "签发会话失败")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    tok,
		Path:     "/",
		Expires:  exp,
		HttpOnly: true,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
	s.store.WriteAuditLog(r.Context(), user.Username, "auth.login", user.Username, map[string]any{"role": user.Role})
	writeJSON(w, http.StatusOK, map[string]any{
		"user":  user,
		"token": tok,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if p, _ := s.resolvePrincipal(r); p != nil && !p.IsShare {
		s.store.WriteAuditLog(r.Context(), p.Username, "auth.logout", p.Username, nil)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	p, err := s.resolvePrincipal(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if p == nil {
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated":  true,
		"username":       p.Username,
		"role":           p.Role,
		"is_share":       p.IsShare,
		"share_name":     p.ShareName,
		"scoped_site_id": p.ScopedSiteID,
	})
}
