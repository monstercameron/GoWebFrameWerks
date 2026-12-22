package shared

import (
	"encoding/json"

	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

// The procedures below extend the generated contract with a resource: every
// read and write names a feed, and the server checks access to it.

// FeedArgs names one feed.
type FeedArgs struct {
	FeedID string `json:"feed_id"`
}

// FeedEvent is one committed post at its position in the feed's event log.
type FeedEvent struct {
	Sequence uint64 `json:"sequence"`
	PostID   string `json:"post_id"`
	Body     string `json:"body"`
}

// FeedPage is one feed and the cursor after its last event.
type FeedPage struct {
	FeedID string      `json:"feed_id"`
	Posts  []FeedEvent `json:"posts"`
	Cursor uint64      `json:"cursor"`
}

// PublishArgs publishes Body once under the caller-chosen PostID.
type PublishArgs struct {
	FeedID string `json:"feed_id"`
	PostID string `json:"post_id"`
	Body   string `json:"body"`
}

// WatchArgs resumes a feed subscription after a cursor.
type WatchArgs struct {
	FeedID string `json:"feed_id"`
	After  uint64 `json:"after"`
}

// SuggestArgs asks for a suggestion for one draft.
type SuggestArgs struct {
	FeedID string `json:"feed_id"`
	Body   string `json:"body"`
}

// SuggestEvent carries preview text or, last, the complete candidate.
type SuggestEvent struct {
	Preview   string `json:"preview,omitempty"`
	Candidate string `json:"candidate,omitempty"`
	Done      bool   `json:"done,omitempty"`
}

// The gRPC method names, called natively and through the browser tunnel.
const (
	MethodList    = "/feed.v1.Feed/List"
	MethodPublish = "/feed.v1.Feed/Publish"
	MethodWatch   = "/feed.v1.Feed/Watch"
	MethodSuggest = "/feed.v1.Feed/Suggest"
)

// ReadFeed is the server-rendered and HTTP RPC read of one feed.
var ReadFeed = rpc.Query[FeedArgs, FeedPage](Registry, "feed.read")

// JSON is the message codec of the gRPC methods.
type JSON[T any] struct{}

// Marshal encodes v.
func (JSON[T]) Marshal(v T) ([]byte, error) { return json.Marshal(v) }

// Unmarshal decodes data.
func (JSON[T]) Unmarshal(data []byte) (T, error) {
	var v T
	err := json.Unmarshal(data, &v)
	return v, err
}
