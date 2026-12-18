package plugin

import (
	"context"
	"time"

	"db-g/engine"
	"db-g/plugin/protocol"
)

// rpcCarrier 是 *Session 及其包装器共同暴露的内部调用入口。
type rpcCarrier interface {
	rpcSession(ctx context.Context, method string, build func(string) any, out any) error
}

func v2Call(ctx context.Context, s engine.Session, method string, build func(string) any, out any) error {
	carrier, ok := s.(rpcCarrier)
	if !ok {
		return engine.NewUserError(engine.ErrSessionClosed, "")
	}
	return carrier.rpcSession(ctx, method, build, out)
}

// v2Base 是所有 v2 包装器的基座：保留 Session 方法，并在 manifest 声明
// server-info 时提供 ServerInfoer（未声明时返回空信息，不影响 UI）。
type v2Base struct {
	engine.Session
	serverInfo bool
}

func (b v2Base) ServerInfo(ctx context.Context) (engine.ServerInfo, error) {
	if !b.serverInfo {
		return engine.ServerInfo{}, nil
	}
	var wire protocol.ServerInfoResult
	if err := v2Call(ctx, b.Session, protocol.MethodServerInfo, func(id string) any {
		return protocol.SessionParams{SessionID: id}
	}, &wire); err != nil {
		return engine.ServerInfo{}, err
	}
	return engine.ServerInfo{Database: wire.Database, Version: wire.Version}, nil
}

// healthSession 提供 HealthReporter。
type healthSession struct{ v2Base }

func (s *healthSession) Health(ctx context.Context) (engine.Health, error) {
	var wire protocol.Health
	if err := v2Call(ctx, s.Session, protocol.MethodHealthGet, func(id string) any {
		return protocol.HealthParams{SessionID: id, TimeoutMS: timeoutMS(ctx)}
	}, &wire); err != nil {
		return engine.Health{}, err
	}
	return engine.Health{
		Status:   engine.HealthStatus(wire.Status),
		Version:  wire.Version,
		Message:  wire.Message,
		Duration: time.Duration(wire.Duration) * time.Millisecond,
		Extras:   propertiesFromWire(wire.Extras),
	}, nil
}

// resourceMethods 实现资源浏览；通过嵌入暴露给 recordMethods。
type resourceMethods struct{ v2Base }

func (r resourceMethods) ResourceRoots(ctx context.Context) ([]engine.Resource, error) {
	var wire protocol.ResourcesRootsResult
	if err := v2Call(ctx, r.Session, protocol.MethodResourcesRoots, func(id string) any {
		return protocol.ResourcesRootsParams{SessionID: id, TimeoutMS: timeoutMS(ctx)}
	}, &wire); err != nil {
		return nil, err
	}
	return resourcesFromWire(wire.Resources), nil
}

func (r resourceMethods) ResourceChildren(ctx context.Context, id engine.ResourceID, cursor, filter string, limit int) (*engine.ResourcePage, error) {
	var wire protocol.ResourcePage
	if err := v2Call(ctx, r.Session, protocol.MethodResourcesChildren, func(sid string) any {
		return protocol.ResourcesChildrenParams{
			SessionID: sid, ID: string(id), Cursor: cursor, Filter: filter,
			Limit: clampPage(limit, engine.MaxResourcePage), TimeoutMS: timeoutMS(ctx),
		}
	}, &wire); err != nil {
		return nil, err
	}
	return &engine.ResourcePage{
		Resources: resourcesFromWire(wire.Resources),
		Cursor:    wire.Cursor,
		Done:      wire.Done,
	}, nil
}

func (r resourceMethods) RunResourceAction(ctx context.Context, id engine.ResourceID, action string) (*engine.ResourceActionResult, error) {
	var wire protocol.ResourceActionResult
	if err := v2Call(ctx, r.Session, protocol.MethodResourcesAction, func(sid string) any {
		return protocol.ResourceActionParams{
			SessionID: sid, ID: string(id), Action: action, TimeoutMS: timeoutMS(ctx),
		}
	}, &wire); err != nil {
		return nil, err
	}
	body, truncated := wire.Body, wire.Truncated
	if len(body) > engine.MaxRecordBody {
		body, truncated = body[:engine.MaxRecordBody], true
	}
	return &engine.ResourceActionResult{
		Title:      wire.Title,
		Properties: propertiesFromWire(wire.Properties),
		Body:       append([]byte(nil), body...),
		Truncated:  truncated,
		Refresh:    wire.Refresh,
	}, nil
}

func (r resourceMethods) ResourceDetail(ctx context.Context, id engine.ResourceID) (*engine.ResourceDetail, error) {
	var wire protocol.ResourceDetail
	if err := v2Call(ctx, r.Session, protocol.MethodResourcesDetail, func(sid string) any {
		return protocol.ResourceDetailParams{SessionID: sid, ID: string(id), TimeoutMS: timeoutMS(ctx)}
	}, &wire); err != nil {
		return nil, err
	}
	return &engine.ResourceDetail{Properties: propertiesFromWire(wire.Properties)}, nil
}

// recordMethods 实现记录分页与详情；记录依赖资源，所以嵌入 resourceMethods。
type recordMethods struct{ resourceMethods }

func (r recordMethods) RecordPage(ctx context.Context, id engine.ResourceID, cursor string, limit int) (*engine.RecordPage, error) {
	var wire protocol.RecordPage
	if err := v2Call(ctx, r.Session, protocol.MethodRecordsPage, func(sid string) any {
		return protocol.RecordsPageParams{
			SessionID: sid, ResourceID: string(id), Cursor: cursor,
			Limit: clampPage(limit, engine.MaxRecordPage), TimeoutMS: timeoutMS(ctx),
		}
	}, &wire); err != nil {
		return nil, err
	}
	out := &engine.RecordPage{
		Columns: append([]string(nil), wire.Columns...),
		IDs:     append([]string(nil), wire.IDs...),
		Cursor:  wire.Cursor,
		Done:    wire.Done,
		Total:   wire.Total,
	}
	if len(wire.Rows) > 0 {
		out.Rows = make([][]any, len(wire.Rows))
		for i, row := range wire.Rows {
			decoded, err := protocol.DecodeRow(row)
			if err != nil {
				return nil, err
			}
			out.Rows[i] = decoded
		}
	}
	return out, nil
}

func (r recordMethods) RecordDetail(ctx context.Context, id engine.ResourceID, recordID string) (*engine.RecordDetail, error) {
	var wire protocol.RecordDetail
	if err := v2Call(ctx, r.Session, protocol.MethodRecordsDetail, func(sid string) any {
		return protocol.RecordsDetailParams{
			SessionID: sid, ResourceID: string(id), RecordID: recordID, TimeoutMS: timeoutMS(ctx),
		}
	}, &wire); err != nil {
		return nil, err
	}
	row, err := protocol.DecodeRow(wire.Row)
	if err != nil {
		return nil, err
	}
	body, truncated := wire.Body, wire.Truncated
	if len(body) > engine.MaxRecordBody {
		body, truncated = body[:engine.MaxRecordBody], true
	}
	return &engine.RecordDetail{
		Columns:   append([]string(nil), wire.Columns...),
		Row:       row,
		Body:      append([]byte(nil), body...),
		Truncated: truncated,
	}, nil
}

type resourceSession struct{ resourceMethods }

type resourceHealthSession struct {
	resourceMethods
	engine.HealthReporter
}

type recordSession struct{ recordMethods }

type recordHealthSession struct {
	recordMethods
	engine.HealthReporter
}

func exportResource(ctx context.Context, session engine.Session, id engine.ResourceID, cursor string, opts engine.ResourceExportOptions) (*engine.ResourceExportPage, error) {
	var wire protocol.ResourceExportResult
	if err := v2Call(ctx, session, protocol.MethodResourcesExport, func(sid string) any {
		return protocol.ResourceExportParams{
			SessionID: sid, ResourceID: string(id), Cursor: cursor, Format: opts.Format,
			TimeoutMS: timeoutMS(ctx),
		}
	}, &wire); err != nil {
		return nil, err
	}
	return &engine.ResourceExportPage{
		Data:    append([]byte(nil), wire.Data...),
		Next:    wire.Next,
		Done:    wire.Done,
		Entries: wire.Entries,
	}, nil
}

type resourceExportSession struct{ resourceSession }

func (s resourceExportSession) ExportResource(ctx context.Context, id engine.ResourceID, cursor string, opts engine.ResourceExportOptions) (*engine.ResourceExportPage, error) {
	return exportResource(ctx, s.resourceSession.Session, id, cursor, opts)
}

type resourceHealthExportSession struct{ resourceHealthSession }

func (s resourceHealthExportSession) ExportResource(ctx context.Context, id engine.ResourceID, cursor string, opts engine.ResourceExportOptions) (*engine.ResourceExportPage, error) {
	return exportResource(ctx, s.resourceHealthSession.Session, id, cursor, opts)
}

type recordExportSession struct{ recordSession }

func (s recordExportSession) ExportResource(ctx context.Context, id engine.ResourceID, cursor string, opts engine.ResourceExportOptions) (*engine.ResourceExportPage, error) {
	return exportResource(ctx, s.recordSession.Session, id, cursor, opts)
}

type recordHealthExportSession struct{ recordHealthSession }

func (s recordHealthExportSession) ExportResource(ctx context.Context, id engine.ResourceID, cursor string, opts engine.ResourceExportOptions) (*engine.ResourceExportPage, error) {
	return exportResource(ctx, s.recordHealthSession.Session, id, cursor, opts)
}

func resourcesFromWire(in []protocol.Resource) []engine.Resource {
	out := make([]engine.Resource, len(in))
	for i, r := range in {
		actions := make([]engine.ResourceAction, len(r.Actions))
		for j, a := range r.Actions {
			actions[j] = engine.ResourceAction{ID: a.ID, Label: a.Label, Labels: a.Labels, Destructive: a.Destructive}
		}
		out[i] = engine.Resource{
			ID: engine.ResourceID(r.ID), Parent: engine.ResourceID(r.Parent),
			Kind: r.Kind, Name: r.Name, Label: r.Label,
			HasChildren: r.HasChildren, Badge: r.Badge,
			Actions: actions,
		}
	}
	return out
}

func propertiesFromWire(in []protocol.Property) []engine.Property {
	out := make([]engine.Property, len(in))
	for i, p := range in {
		out[i] = engine.Property{Key: p.Key, Label: p.Label, Value: p.Value}
	}
	return out
}

func clampPage(limit, max int) int {
	if limit <= 0 {
		return max
	}
	if limit > max {
		return max
	}
	return limit
}
