package main

// The typed procedure declarations are inspected by fw check without loading
// server adapters from the browser dependency graph.
func bindFeed(client procedureClient) {
	rpc.Query[struct{}, []shared.Item](client, "feed.list", listFeed)
	rpc.Action[shared.Publish, shared.Item](client, "feed.publish", publishFeed)
}
