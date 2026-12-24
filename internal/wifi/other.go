//go:build !linux && !darwin && !windows

package wifi

import (
	"context"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/measure"
)

func current(context.Context) (Info, error) {
	return Info{Signal: measure.NoneAs[int](measure.Unsupported, "platform not supported"),
		Noise: measure.NoneAs[int](measure.Unsupported, "platform not supported")}, nil
}
func password(context.Context, string) (string, error) { return "", nil }
func security(context.Context, string) string          { return "" }
func saved(context.Context) ([]Saved, error)           { return []Saved{}, nil }
func channelBusy(context.Context, string, int) measure.M[float64] {
	return measure.NoneAs[float64](measure.Unsupported, "platform not supported")
}
func retryRate(context.Context, string, time.Duration) measure.M[float64] {
	return measure.NoneAs[float64](measure.Unsupported, "platform not supported")
}
