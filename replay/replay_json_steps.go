package replay

func (p *jsonParser) parseStep() (Step, error) {
	p.skipWS()
	if !p.consume('{') {
		return Step{}, replayErr("replay: expected JSON object for step")
	}
	var st Step
	p.skipWS()
	if !p.peek('}') {
		for {
			key, err := p.parseString()
			if err != nil {
				return Step{}, err
			}
			p.skipWS()
			if !p.consume(':') {
				return Step{}, replayErr("replay: expected ':' in step")
			}
			p.skipWS()
			switch key {
			case "seq":
				v, err := p.parseInt64()
				if err != nil {
					return Step{}, err
				}
				st.Seq = int(v)
			case "offsetMs":
				v, err := p.parseInt64()
				if err != nil {
					return Step{}, err
				}
				st.OffsetMs = v
			case "kind":
				v, err := p.parseString()
				if err != nil {
					return Step{}, err
				}
				st.Kind = EventKind(v)
			case "selector":
				v, err := p.parseStringOrNull()
				if err != nil {
					return Step{}, err
				}
				st.Selector = v
			case "value":
				v, err := p.parseStringOrNull()
				if err != nil {
					return Step{}, err
				}
				st.Value = v
			case "target":
				v, err := p.parseStringOrNull()
				if err != nil {
					return Step{}, err
				}
				st.Target = v
			case "meta":
				m, err := p.parseStringMap()
				if err != nil {
					return Step{}, err
				}
				st.Meta = m
			default:
				if err := p.skipValue(); err != nil {
					return Step{}, err
				}
			}
			p.skipWS()
			if p.consume(',') {
				p.skipWS()
				continue
			}
			break
		}
	}
	if !p.consume('}') {
		return Step{}, replayErr("replay: expected '}' closing step object")
	}
	return st, nil
}

func (p *jsonParser) parseStringMap() (map[string]string, error) {
	if p.consumeLiteral("null") {
		return nil, nil
	}
	if !p.consume('{') {
		return nil, replayErr("replay: expected JSON object for meta")
	}
	p.skipWS()
	if p.consume('}') {
		return nil, nil
	}
	m := make(map[string]string)
	for {
		k, err := p.parseString()
		if err != nil {
			return nil, err
		}
		p.skipWS()
		if !p.consume(':') {
			return nil, replayErr("replay: expected ':' in meta object")
		}
		p.skipWS()
		v, err := p.parseStringOrNull()
		if err != nil {
			return nil, err
		}
		m[k] = v
		p.skipWS()
		if p.consume(',') {
			p.skipWS()
			continue
		}
		if p.consume('}') {
			return m, nil
		}
		return nil, replayErr("replay: expected ',' or '}' in meta object")
	}
}

func (p *jsonParser) skipValue() error {
	return p.skipValueDepth(0)
}

func (p *jsonParser) skipValueDepth(depth int) error {
	p.skipWS()
	if p.pos >= len(p.data) {
		return replayErr("replay: unexpected end of JSON")
	}
	switch p.data[p.pos] {
	case '"':
		_, err := p.parseString()
		return err
	case '{':
		if depth >= maxJSONDepth {
			return replayErr("replay: JSON nesting depth exceeds maximum allowed")
		}
		p.pos++
		p.skipWS()
		if p.consume('}') {
			return nil
		}
		for {
			if _, err := p.parseString(); err != nil {
				return err
			}
			p.skipWS()
			if !p.consume(':') {
				return replayErr("replay: expected ':' in skipped object")
			}
			if err := p.skipValueDepth(depth + 1); err != nil {
				return err
			}
			p.skipWS()
			if p.consume(',') {
				p.skipWS()
				continue
			}
			if p.consume('}') {
				return nil
			}
			return replayErr("replay: unterminated skipped object")
		}
	case '[':
		if depth >= maxJSONDepth {
			return replayErr("replay: JSON nesting depth exceeds maximum allowed")
		}
		p.pos++
		p.skipWS()
		if p.consume(']') {
			return nil
		}
		for {
			if err := p.skipValueDepth(depth + 1); err != nil {
				return err
			}
			p.skipWS()
			if p.consume(',') {
				p.skipWS()
				continue
			}
			if p.consume(']') {
				return nil
			}
			return replayErr("replay: unterminated skipped array")
		}
	case 't':
		if p.consumeLiteral("true") {
			return nil
		}
		return replayErr("replay: invalid JSON literal")
	case 'f':
		if p.consumeLiteral("false") {
			return nil
		}
		return replayErr("replay: invalid JSON literal")
	case 'n':
		if p.consumeLiteral("null") {
			return nil
		}
		return replayErr("replay: invalid JSON literal")
	default:
		return p.skipNumber()
	}
}
