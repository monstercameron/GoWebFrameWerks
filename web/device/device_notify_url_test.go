//go:build !js || !wasm

package device_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

func TestNotificationURLOnMock(t *testing.T) {
	mock := device.NewMock()
	mock.NotificationPerm = device.NotificationGranted
	ctx := device.WithMock(context.Background(), mock)

	order := ""
	handle, err := device.ShowNotificationWithOptions(ctx, device.NotificationOptions{
		Title: "T", URL: "/n?open=7", OnClick: func() { order += "click" },
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := mock.NotificationOptions[0].URL; got != "/n?open=7" {
		t.Errorf("recorded URL = %q, want /n?open=7", got)
	}
	mock.TriggerNotificationClick(0)
	handle.Close()
	mock.TriggerNotificationClick(0)
	if want := []string{"/n?open=7"}; !slices.Equal(mock.OpenedURLs, want) || order != "click" {
		t.Errorf("OpenedURLs = %q, callbacks = %q, want %q and one click", mock.OpenedURLs, order, want)
	}
}

func TestNotificationURLValidationOnMock(t *testing.T) {
	tests := []struct {
		url string
		ok  bool
	}{
		{"", true},
		{"/n", true},
		{"n?open=7", true},
		{"#/n", true},
		{"https://app.test/n", true},
		{"//evil.test/n", false},
		{`/\evil.test/n`, false},
		{"/\t/evil.test/n", false},
		{"javascript:alert(1)", false},
		{"blob:https://app.test/1", false},
		{"https:", false},
	}
	for _, tc := range tests {
		t.Run(tc.url, func(t *testing.T) {
			mock := device.NewMock()
			mock.NotificationPerm = device.NotificationGranted
			_, err := device.ShowNotificationWithOptions(device.WithMock(context.Background(), mock), device.NotificationOptions{Title: "T", URL: tc.url})
			if tc.ok && err != nil {
				t.Errorf("error = %v, want nil", err)
			}
			if !tc.ok && (!errors.Is(err, device.ErrInvalidNotificationURL) || len(mock.Notifications) != 0) {
				t.Errorf("error = %v with %d shown, want ErrInvalidNotificationURL and none", err, len(mock.Notifications))
			}
		})
	}
}
