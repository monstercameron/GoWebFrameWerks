package app

import "testing"

func TestParseRootMargin(t *testing.T) {
	px := func(v float64) viewportEdge { return viewportEdge{value: v} }
	pct := func(v float64) viewportEdge { return viewportEdge{value: v, percent: true} }
	cases := []struct {
		name string
		in   string
		want viewportMargin
	}{
		{name: "empty is zero", in: "", want: viewportMargin{}},
		{name: "one px value", in: "200px", want: viewportMargin{top: px(200), right: px(200), bottom: px(200), left: px(200)}},
		{name: "two values", in: "10px 20px", want: viewportMargin{top: px(10), right: px(20), bottom: px(10), left: px(20)}},
		{name: "three values", in: "1px 2px 3px", want: viewportMargin{top: px(1), right: px(2), bottom: px(3), left: px(2)}},
		{name: "four values", in: "1px 2px 3px 4px", want: viewportMargin{top: px(1), right: px(2), bottom: px(3), left: px(4)}},
		{name: "percent", in: "-10% 0px", want: viewportMargin{top: pct(-10), right: px(0), bottom: pct(-10), left: px(0)}},
		{name: "unitless is pixels", in: "50", want: viewportMargin{top: px(50), right: px(50), bottom: px(50), left: px(50)}},
		{name: "five values is malformed", in: "1px 2px 3px 4px 5px", want: viewportMargin{}},
		{name: "bad unit is malformed", in: "10em", want: viewportMargin{}},
		{name: "NaN is malformed", in: "NaNpx", want: viewportMargin{}},
		{name: "Inf is malformed", in: "Infpx", want: viewportMargin{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseRootMargin(tc.in); got != tc.want {
				t.Errorf("parseRootMargin(%q) got %+v, want %+v", tc.in, got, tc.want)
			}
		})
	}
}

func TestIntersectsViewport(t *testing.T) {
	const vw, vh = 800.0, 600.0
	zero := viewportMargin{}
	grow200 := parseRootMargin("200px")
	cases := []struct {
		name string
		rect viewportRect
		m    viewportMargin
		want bool
	}{
		{name: "fully inside", rect: viewportRect{top: 10, bottom: 50, left: 10, right: 50}, m: zero, want: true},
		{name: "below the fold", rect: viewportRect{top: 700, bottom: 750, left: 10, right: 50}, m: zero, want: false},
		{name: "below fold within 200px margin", rect: viewportRect{top: 700, bottom: 750, left: 10, right: 50}, m: grow200, want: true},
		{name: "below fold beyond margin", rect: viewportRect{top: 900, bottom: 950, left: 10, right: 50}, m: grow200, want: false},
		{name: "edge contact counts", rect: viewportRect{top: 600, bottom: 640, left: 10, right: 50}, m: zero, want: true},
		{name: "above viewport", rect: viewportRect{top: -200, bottom: -100, left: 10, right: 50}, m: zero, want: false},
		{name: "left of viewport", rect: viewportRect{top: 10, bottom: 50, left: -100, right: -20}, m: zero, want: false},
		{name: "percent margin", rect: viewportRect{top: 650, bottom: 700, left: 10, right: 50}, m: parseRootMargin("20%"), want: true},
		{name: "empty rect never counts", rect: viewportRect{}, m: grow200, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := intersectsViewport(tc.rect, vw, vh, tc.m); got != tc.want {
				t.Errorf("intersectsViewport got %v, want %v", got, tc.want)
			}
		})
	}
}
