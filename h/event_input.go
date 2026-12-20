package h

// InputData returns the text an input or beforeinput event inserts (the
// event's data property), or "" when the event carries none, such as a
// deletion. In the browser it is read from the event when called, so events
// that never ask pay nothing; natively it returns what a test harness such as
// testkit set.
func (e Event) InputData() string { return eventInputData(e) }

// InputType returns the inputType of an input or beforeinput event, for
// example "insertText", "insertCompositionText" or "deleteContentBackward",
// or "" for other events. It is read like InputData.
func (e Event) InputType() string { return eventInputType(e) }
