package scan

import "github.com/Hedronite/cubit/internal/contain"

func ctxcollectRefuser() (*contain.Refuser, error) {
	return contain.NewRefuser("/nonexistent-home", nil, "")
}
