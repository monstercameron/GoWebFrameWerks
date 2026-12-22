package rpc

// QueryDef is a typed read-only RPC query contract.
type QueryDef[In, Out any] struct {
	m *procMeta
}

func (q *QueryDef[In, Out]) procedure() {}

// Name returns the query procedure name.
func (q *QueryDef[In, Out]) Name() string    { return q.m.name }
func (q *QueryDef[In, Out]) meta() *procMeta { return q.m }

// Query registers a typed QueryDef on reg.
func Query[In, Out any](reg *Registry, name string, opts ...QueryOption) *QueryDef[In, Out] {
	var cfg procConfig
	for _, opt := range opts {
		if opt != nil {
			opt.queryOption(&cfg)
		}
	}
	m := reg.register(name, KindQuery, cfg)
	return &QueryDef[In, Out]{m: m}
}

// ActionDef is a typed mutating RPC action contract.
type ActionDef[In, Out any] struct {
	m *procMeta
}

func (a *ActionDef[In, Out]) procedure() {}

// Name returns the action procedure name.
func (a *ActionDef[In, Out]) Name() string    { return a.m.name }
func (a *ActionDef[In, Out]) meta() *procMeta { return a.m }

// Action registers a typed ActionDef on reg.
func Action[In, Out any](reg *Registry, name string, opts ...ActionOption) *ActionDef[In, Out] {
	var cfg procConfig
	for _, opt := range opts {
		if opt != nil {
			opt.actionOption(&cfg)
		}
	}
	m := reg.register(name, KindAction, cfg)
	return &ActionDef[In, Out]{m: m}
}

// StreamDef is a typed server-sent event stream RPC contract.
type StreamDef[In, Out any] struct {
	m *procMeta
}

// Name returns the stream procedure name.
func (s *StreamDef[In, Out]) Name() string    { return s.m.name }
func (s *StreamDef[In, Out]) meta() *procMeta { return s.m }

// Stream registers a typed StreamDef on reg.
func Stream[In, Out any](reg *Registry, name string, opts ...StreamOption) *StreamDef[In, Out] {
	var cfg procConfig
	for _, opt := range opts {
		if opt != nil {
			opt.streamOption(&cfg)
		}
	}
	m := reg.register(name, KindStream, cfg)
	return &StreamDef[In, Out]{m: m}
}
