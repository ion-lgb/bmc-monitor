package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ion-lgb/bmc-monitor/internal/model"
)

// --------------------------------------------------------------------------
// SEL 硬件事件日志入库与检索
// --------------------------------------------------------------------------

// IngestSELBatches 幂等写入一批 SEL 事件日志（按 server_id + record_id + occurred_at 去重）。
func (s *Store) IngestSELBatches(ctx context.Context, batches []model.SELBatch) error {
	if len(batches) == 0 {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	for _, b := range batches {
		for _, ev := range b.Events {
			rawJSON, _ := json.Marshal(ev.RawJSON)
			if len(rawJSON) == 0 {
				rawJSON = []byte("{}")
			}
			_, err := tx.Exec(ctx, `
				INSERT INTO sel_events (server_id, record_id, occurred_at, severity, sensor_type, message, raw_json)
				VALUES ($1, $2, $3, $4, $5, $6, $7)
				ON CONFLICT (server_id, record_id, occurred_at) DO NOTHING`,
				ev.ServerID, ev.RecordID, ev.OccurredAt, ev.Severity, ev.SensorType, ev.Message, rawJSON,
			)
			if err != nil {
				if strings.Contains(err.Error(), "foreign key") {
					continue
				}
				return fmt.Errorf("写入 sel_events 失败: %w", err)
			}
		}
	}
	return tx.Commit(ctx)
}

// ListServerSELEvents 按时间倒序查询单台服务器的 SEL 硬件事件日志。
func (s *Store) ListServerSELEvents(ctx context.Context, serverID uuid.UUID, severity string, limit int) ([]model.SELEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var (
		rows pgx.Rows
		err  error
	)
	sev := strings.ToLower(strings.TrimSpace(severity))
	if sev != "" && sev != "all" {
		rows, err = s.pool.Query(ctx, `
			SELECT id, server_id, record_id, occurred_at, severity, sensor_type, message, raw_json
			FROM sel_events
			WHERE server_id = $1 AND severity = $2
			ORDER BY occurred_at DESC, id DESC
			LIMIT $3`, serverID, sev, limit)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT id, server_id, record_id, occurred_at, severity, sensor_type, message, raw_json
			FROM sel_events
			WHERE server_id = $1
			ORDER BY occurred_at DESC, id DESC
			LIMIT $2`, serverID, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.SELEvent
	for rows.Next() {
		var (
			ev      model.SELEvent
			rawJSON []byte
		)
		if err := rows.Scan(&ev.ID, &ev.ServerID, &ev.RecordID, &ev.OccurredAt, &ev.Severity, &ev.SensorType, &ev.Message, &rawJSON); err != nil {
			return nil, err
		}
		if len(rawJSON) > 0 {
			_ = json.Unmarshal(rawJSON, &ev.RawJSON)
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// --------------------------------------------------------------------------
// 机柜可视化视图聚合（DCIM Rack View）
// --------------------------------------------------------------------------

// GetRackViews 返回每个机柜的功耗负载、热力指标与按 U 位排列的服务器清单。
func (s *Store) GetRackViews(ctx context.Context, siteID *uuid.UUID) ([]model.RackView, error) {
	var (
		rows pgx.Rows
		err  error
	)
	if siteID != nil {
		rows, err = s.pool.Query(ctx, `
			SELECT r.id, r.site_id, st.name, r.name, r.total_u, r.power_budget_watts, r.created_at
			FROM racks r
			JOIN sites st ON st.id = r.site_id
			WHERE r.site_id = $1
			ORDER BY st.name ASC, r.name ASC`, *siteID)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT r.id, r.site_id, st.name, r.name, r.total_u, r.power_budget_watts, r.created_at
			FROM racks r
			JOIN sites st ON st.id = r.site_id
			ORDER BY st.name ASC, r.name ASC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var views []model.RackView
	indexByRack := make(map[uuid.UUID]int)
	for rows.Next() {
		var rv model.RackView
		if err := rows.Scan(&rv.ID, &rv.SiteID, &rv.SiteName, &rv.Name, &rv.TotalU, &rv.PowerBudgetWatts, &rv.CreatedAt); err != nil {
			return nil, err
		}
		rv.Servers = []model.Server{}
		indexByRack[rv.ID] = len(views)
		views = append(views, rv)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	servers, err := s.ListServers(ctx, siteID, "")
	if err != nil {
		return nil, err
	}

	for _, srv := range servers {
		if srv.RackID == nil {
			continue
		}
		idx, ok := indexByRack[*srv.RackID]
		if !ok {
			continue
		}
		rv := &views[idx]
		rv.Servers = append(rv.Servers, srv)
		rv.ServerCount++
		if srv.Live != nil {
			switch srv.Live.Status {
			case model.StatusUp:
				rv.OnlineCount++
			case model.StatusPartial:
				rv.PartialCount++
			case model.StatusDown:
				rv.DownCount++
			}
			if srv.Live.Status == model.StatusUp || srv.Live.Status == model.StatusPartial {
				if srv.Live.TotalPowerWatts != nil {
					rv.TotalPowerWatts += *srv.Live.TotalPowerWatts
				}
				if srv.Live.MaxCPUTempC != nil {
					if rv.MaxCPUTempC == nil || *srv.Live.MaxCPUTempC > *rv.MaxCPUTempC {
						v := *srv.Live.MaxCPUTempC
						rv.MaxCPUTempC = &v
					}
				}
				if srv.Live.InletTempC != nil {
					if rv.MinInletTempC == nil || *srv.Live.InletTempC < *rv.MinInletTempC {
						v := *srv.Live.InletTempC
						rv.MinInletTempC = &v
					}
				}
			}
		}
	}

	for i := range views {
		rv := &views[i]
		rv.TotalPowerWatts = math.Round(rv.TotalPowerWatts*10) / 10
		if rv.PowerBudgetWatts > 0 {
			rv.PowerUtilPct = math.Round((rv.TotalPowerWatts/rv.PowerBudgetWatts)*1000) / 10
		}
		// 按 U 位从高到低排列（与真实机柜从上到下视角一致）
		sort.Slice(rv.Servers, func(a, b int) bool {
			ua, ub := 0, 0
			if rv.Servers[a].UPos != nil {
				ua = *rv.Servers[a].UPos
			}
			if rv.Servers[b].UPos != nil {
				ub = *rv.Servers[b].UPos
			}
			if ua != ub {
				return ua > ub
			}
			return rv.Servers[a].BMCIP < rv.Servers[b].BMCIP
		})
	}

	return views, nil
}

// --------------------------------------------------------------------------
// 拓扑删除操作
// --------------------------------------------------------------------------

func (s *Store) DeleteSite(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM sites WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteRack(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM racks WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteZone(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM zones WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}
