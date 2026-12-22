package cdp

import "context"

// QueryObjects returns the ID of an array of every object that inherits from
// prototypeObjectID, grouped under objectGroup.
func (s *Session) QueryObjects(ctx context.Context, prototypeObjectID, objectGroup string) (string, error) {
	var out struct {
		Objects struct {
			ObjectID string `json:"objectId"`
		} `json:"objects"`
	}
	if err := s.Call(ctx, "Runtime.queryObjects", map[string]any{"prototypeObjectId": prototypeObjectID, "objectGroup": objectGroup}, &out); err != nil {
		return "", err
	}
	return out.Objects.ObjectID, nil
}
