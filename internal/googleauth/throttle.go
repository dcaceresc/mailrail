package googleauth

import (
	"context"
	"errors"
	"net/http"
	"time"

	"mailrail/internal/google"
)

const (
	// Gmail limita las unidades de cuota por usuario y segundo; espaciar las
	// lecturas evita cortar la sincronización a mitad de la bandeja.
	requestPace = 60 * time.Millisecond
	retryBase   = 250 * time.Millisecond
	retryLimit  = 3
)

func pace(ctx context.Context) error {
	timer := time.NewTimer(requestPace)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func transient(err error) bool {
	var status *google.StatusError
	if errors.As(err, &status) {
		return status.Code == http.StatusTooManyRequests || status.Code >= 500
	}
	return false
}

// request espacia las llamadas y repite solo fallos transitorios de Gmail.
func request[T any](ctx context.Context, call func() (T, error)) (T, error) {
	var zero T
	var last error
	for attempt := 0; attempt < retryLimit; attempt++ {
		if err := pace(ctx); err != nil {
			return zero, err
		}
		value, err := call()
		if err == nil {
			return value, nil
		}
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		if !transient(err) {
			return zero, err
		}
		last = err
		if attempt+1 < retryLimit {
			timer := time.NewTimer(retryBase << attempt)
			select {
			case <-ctx.Done():
				timer.Stop()
				return zero, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return zero, last
}
