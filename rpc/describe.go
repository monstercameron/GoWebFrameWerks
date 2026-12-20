package rpc

// ProcedureDescriptor is a sealed, read-only description of a registered form
// or upload procedure. It has no exported fields and no way to invoke or
// mutate the procedure, so code outside rpc (an admission layer, a gateway,
// documentation tooling) can inspect it safely. Its zero value describes
// nothing; use Registry.Descriptor to obtain one.
type ProcedureDescriptor struct {
	name         string
	kind         ProcedureKind
	form         bool
	maxBody      int64
	maxMultipart int64
	maxMemory    int64
	uploadField  string
	requestTypes []string
	fileTypes    []string
}

// Descriptor returns the descriptor of the form or upload procedure registered
// under name. It reports false for an unknown name and for procedures that
// are neither a form (HandleForm) nor an upload (UploadProc, RegisterUpload).
func (r *Registry) Descriptor(name string) (ProcedureDescriptor, bool) {
	if r == nil {
		return ProcedureDescriptor{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	m := r.procs[name]
	if m == nil {
		return ProcedureDescriptor{}, false
	}
	switch {
	case m.form:
		return ProcedureDescriptor{
			name:         m.name,
			kind:         m.kind,
			form:         true,
			maxBody:      m.maxBodyBytes,
			maxMultipart: m.formMultipart,
			maxMemory:    m.maxUploadMemory,
			requestTypes: []string{"application/x-www-form-urlencoded", "multipart/form-data"},
		}, true
	case m.kind == KindUpload:
		return ProcedureDescriptor{
			name:         m.name,
			kind:         m.kind,
			maxBody:      m.maxBodyBytes,
			maxMultipart: m.maxBodyBytes,
			maxMemory:    m.maxUploadMemory,
			uploadField:  m.uploadField,
			requestTypes: []string{"multipart/form-data"},
			fileTypes:    append([]string(nil), m.allowedContentTypes...),
		}, true
	}
	return ProcedureDescriptor{}, false
}

// Name returns the procedure name.
func (d ProcedureDescriptor) Name() string { return d.name }

// Kind returns the procedure kind: KindAction for a form, KindUpload for an
// upload.
func (d ProcedureDescriptor) Kind() ProcedureKind { return d.kind }

// IsForm reports whether the procedure is a form registered with HandleForm.
func (d ProcedureDescriptor) IsForm() bool { return d.form }

// MaxBodyBytes returns the body limit for url-encoded requests (forms) or
// multipart requests (uploads).
func (d ProcedureDescriptor) MaxBodyBytes() int64 { return d.maxBody }

// MaxMultipartBytes returns the body limit for multipart requests.
func (d ProcedureDescriptor) MaxMultipartBytes() int64 { return d.maxMultipart }

// MaxMemory returns how many multipart bytes are held in memory before parts
// spill to temporary files. For an upload without WithMaxUploadMemory it is
// 0, meaning the framework default.
func (d ProcedureDescriptor) MaxMemory() int64 { return d.maxMemory }

// UploadField returns the multipart field an upload requires, or "" when any
// field is accepted or the procedure is a form.
func (d ProcedureDescriptor) UploadField() string { return d.uploadField }

// RequestContentTypes returns the request Content-Type media types the
// procedure accepts. The caller owns the returned slice.
func (d ProcedureDescriptor) RequestContentTypes() []string {
	return append([]string(nil), d.requestTypes...)
}

// FileContentTypes returns the media types (or "type/*" wildcards) an upload
// accepts for its file, or nil when any type is accepted. The caller owns the
// returned slice.
func (d ProcedureDescriptor) FileContentTypes() []string {
	return append([]string(nil), d.fileTypes...)
}
