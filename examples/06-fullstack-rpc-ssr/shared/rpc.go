// Package shared defines the typed RPC contracts shared between the Wasm
// client and native Go server.
package shared

import "github.com/monstercameron/GoWebFrameWerks/rpc"

// Post represents a single feed item returned by LoadFeed and CreatePost.
type Post struct {
	ID     string `json:"id"`
	Author string `json:"author"`
	Body   string `json:"body"`
}

// FeedRequest configures a LoadFeed query.
type FeedRequest struct {
	Limit int `json:"limit"`
}

// FeedResponse holds the posts returned by LoadFeed.
type FeedResponse struct {
	Posts []Post `json:"posts"`
}

// CreatePostRequest carries the payload for CreatePost.
type CreatePostRequest struct {
	Author string `json:"author"`
	Body   string `json:"body"`
}

// CreatePostResponse returns the newly created post.
type CreatePostResponse struct {
	Post Post `json:"post"`
}

// LiveEventsRequest subscribes to server-sent post events for a topic.
type LiveEventsRequest struct {
	Topic string `json:"topic"`
}

// LiveEvent represents a single SSE frame emitted by LiveEvents.
type LiveEvent struct {
	Kind string `json:"kind"`
	Post Post   `json:"post"`
}

// RPC is the shared procedure registry for example 06.
var RPC = rpc.NewRegistry()

// LoadFeed is a typed read-only RPC query supporting GET and POST.
var LoadFeed = rpc.Query[FeedRequest, FeedResponse](RPC, "posts.feed", rpc.AllowGET(), rpc.WithTags("feed"))

// CreatePost is a typed mutating RPC action.
var CreatePost = rpc.Action[CreatePostRequest, CreatePostResponse](RPC, "posts.create")

// LiveEvents is a typed SSE stream RPC procedure.
var LiveEvents = rpc.Stream[LiveEventsRequest, LiveEvent](RPC, "posts.events")
