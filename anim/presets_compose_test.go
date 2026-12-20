package anim

import "testing"

func TestPresetsComposeWithTransform(t *testing.T) {
	presets := map[string]Transition{
		"scale":       Scale(),
		"slide up":    Slide(SlideUp),
		"slide down":  Slide(SlideDown),
		"slide left":  Slide(SlideLeft),
		"slide right": Slide(SlideRight),
	}
	for name, tr := range presets {
		t.Run(name, func(t *testing.T) {
			for _, frames := range [][]Keyframe{tr.Enter, tr.Exit} {
				for i, kf := range frames {
					if _, ok := kf["transform"]; ok {
						t.Errorf("keyframe %d sets transform, which replaces the caller's placement: %v", i, kf)
					}
					if _, a := kf["translate"]; !a {
						if _, b := kf["scale"]; !b {
							t.Errorf("keyframe %d sets neither translate nor scale: %v", i, kf)
						}
					}
				}
			}
		})
	}
}
