package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ion-lgb/bmc-monitor/internal/model"
)

func (s *Server) handleServerSEL(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "server id 格式非法")
		return
	}
	severity := strings.TrimSpace(r.URL.Query().Get("severity"))
	limit := 100
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	events, err := s.store.ListServerSELEvents(r.Context(), id, severity, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if events == nil {
		events = []model.SELEvent{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (s *Server) handleRackViews(w http.ResponseWriter, r *http.Request) {
	var siteID *uuid.UUID
	if raw := strings.TrimSpace(r.URL.Query().Get("site_id")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "site_id 格式非法")
			return
		}
		siteID = &id
	}
	siteID = effectiveSiteID(r, siteID)
	views, err := s.store.GetRackViews(r.Context(), siteID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if views == nil {
		views = []model.RackView{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"racks": views})
}

func (s *Server) handleBatchCreateServers(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Servers []serverPayload `json:"servers"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求体 JSON 非法")
		return
	}
	if len(body.Servers) == 0 {
		writeError(w, http.StatusBadRequest, "servers 列表不能为空")
		return
	}
	if len(body.Servers) > 500 {
		writeError(w, http.StatusBadRequest, "单次批量导入最多支持 500 台服务器")
		return
	}

	res := model.BatchImportResult{}
	touchedZones := map[string]bool{}
	for i, item := range body.Servers {
		in, errMsg := parseAndValidateServerPayload(item, true)
		if errMsg != "" {
			res.Failed++
			res.Errors = append(res.Errors, model.BatchImportError{Index: i, BMCIP: item.BMCIP, Error: errMsg})
			continue
		}
		created, err := s.store.CreateServer(r.Context(), in)
		if err != nil {
			res.Failed++
			res.Errors = append(res.Errors, model.BatchImportError{Index: i, BMCIP: item.BMCIP, Error: err.Error()})
			continue
		}
		res.Created++
		touchedZones[created.ZoneName] = true
	}

	for z := range touchedZones {
		_ = s.bus.NotifyTargetsChanged(z)
	}
	s.store.WriteAuditLog(r.Context(), actorName(r), "server.batch_import", "servers", map[string]any{
		"created": res.Created, "failed": res.Failed,
	})
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDeleteSite(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "site id 格式非法")
		return
	}
	err = s.store.DeleteSite(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "机房不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusConflict, "无法删除该机房（可能仍有关联服务器）: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleDeleteRack(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "rack id 格式非法")
		return
	}
	err = s.store.DeleteRack(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "机柜不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleDeleteZone(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "zone id 格式非法")
		return
	}
	err = s.store.DeleteZone(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "Zone 不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusConflict, "无法删除该 Zone（请先移除其下属服务器）: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}
