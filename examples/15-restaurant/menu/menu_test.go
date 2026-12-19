package menu

import "testing"

func TestCatalogIntegrity(t *testing.T) {
	c := Default()
	seen := map[string]bool{}
	for _, it := range c.Items {
		if seen[it.ID] {
			t.Errorf("duplicate item id %q", it.ID)
		}
		seen[it.ID] = true
		if it.Price <= 0 || it.Name.En == "" || it.Name.Es == "" || it.Name.Ar == "" || it.Desc.Ar == "" {
			t.Errorf("item %q is missing a price or a translation", it.ID)
		}
		for _, g := range it.Groups {
			if _, ok := c.Groups[g]; !ok {
				t.Errorf("item %q references unknown group %q", it.ID, g)
			}
		}
	}
	for _, cat := range Categories {
		if len(c.InCategory(cat)) == 0 {
			t.Errorf("category %q is empty", cat)
		}
	}
}

func TestValidateAndPrice(t *testing.T) {
	c := Default()
	steak, _ := c.Item("ribeye")
	tests := []struct {
		name string
		sel  []Sel
		bad  string
		want int64
	}{
		{"missing required temperature", nil, "temp", 0},
		{"valid with sauce", []Sel{{"temp", "mr"}, {"sauce", "pepper"}}, "", 3800 + 200},
		{"two temperatures violate max", []Sel{{"temp", "mr"}, {"temp", "med"}}, "temp", 0},
		{"two sauces violate max", []Sel{{"temp", "mr"}, {"sauce", "pepper"}, {"sauce", "bearn"}}, "sauce", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := c.Validate(steak, tc.sel); got != tc.bad {
				t.Fatalf("got %q, want %q", got, tc.bad)
			}
			if tc.bad == "" {
				if got := int64(c.Price(steak, tc.sel)); got != tc.want {
					t.Errorf("got %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestSearchFoldsAccentsAndLanguages(t *testing.T) {
	c := Default()
	tests := []struct{ q, want string }{
		{"tiramisu", "tiramisu"}, {"tiramisú", "tiramisu"}, {"Hamburguesa", "burger"},
		{"برجر", "burger"}, {"cheddar", ""}, {"mascarpone", "tiramisu"},
	}
	for _, tc := range tests {
		t.Run(tc.q, func(t *testing.T) {
			got := c.Search(tc.q)
			if tc.want == "" {
				return
			}
			found := false
			for _, it := range got {
				found = found || it.ID == tc.want
			}
			if !found {
				t.Errorf("Search(%q) missing %q", tc.q, tc.want)
			}
		})
	}
	if got := len(c.Search("")); got != len(c.Items) {
		t.Errorf("empty query got %d, want %d", got, len(c.Items))
	}
}
