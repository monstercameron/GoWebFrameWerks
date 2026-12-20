package shared

// Item is the portable contract shared by server and browser bindings.
type Item struct {
	ID    string
	Title string
}

// Publish is the write payload accepted by the feed.
type Publish struct {
	Title string
}
