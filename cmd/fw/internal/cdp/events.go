package cdp

// Event names fw subscribes to. Subscribers and the wrappers that enable the
// events use these constants, so a renamed event fails to compile instead of
// silently never arriving.
const (
	EventRuntimeConsoleAPICalled                   = "Runtime.consoleAPICalled"
	EventRuntimeExceptionThrown                    = "Runtime.exceptionThrown"
	EventLogEntryAdded                             = "Log.entryAdded"
	EventAuditIssueAdded                           = "Audits.issueAdded"
	EventNetworkRequestWillBeSent                  = "Network.requestWillBeSent"
	EventNetworkResponseReceived                   = "Network.responseReceived"
	EventNetworkLoadingFinished                    = "Network.loadingFinished"
	EventNetworkLoadingFailed                      = "Network.loadingFailed"
	EventNetworkWebSocketCreated                   = "Network.webSocketCreated"
	EventNetworkWebSocketHandshakeResponseReceived = "Network.webSocketHandshakeResponseReceived"
	EventNetworkWebSocketFrameSent                 = "Network.webSocketFrameSent"
	EventNetworkWebSocketFrameReceived             = "Network.webSocketFrameReceived"
	EventNetworkWebSocketClosed                    = "Network.webSocketClosed"
	EventFetchRequestPaused                        = "Fetch.requestPaused"
	EventTracingComplete                           = "Tracing.tracingComplete"
	EventTargetAttachedToTarget                    = "Target.attachedToTarget"
	EventTargetDetachedFromTarget                  = "Target.detachedFromTarget"
)
