package devhook

// StyleMeta describes one compiled style class or global rule for the dev class
// map that fw_styles and fw_css_coverage use to trace CSS back to Go source.
type StyleMeta struct {
	// Class is the hashed class name; it is empty for a global rule.
	Class string `json:"class,omitempty"`
	// Layer is the cascade layer of the rule's base declarations.
	Layer string `json:"layer"`
	// Selector and Media identify a global rule; both are empty for a class.
	Selector string `json:"selector,omitempty"`
	Media    string `json:"media,omitempty"`
	// Decls holds the declared properties and values, including those of variants.
	Decls map[string]string `json:"decls,omitempty"`
	// Parts names the classes of the styles composed into this class.
	Parts []string `json:"parts,omitempty"`
	// File, Line and Func locate the first caller outside the framework. They are
	// empty for a class compiled by the renderer, which has no such caller.
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`
	Func string `json:"func,omitempty"`
}
