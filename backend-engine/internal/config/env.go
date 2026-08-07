package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"
)

// envPrefix namespaces every variable this package reads.
const envPrefix = "SHAZAM_"

// env reads typed values from the environment, accumulating parse failures instead
// of returning after the first one. A misconfigured deployment usually has more than
// one bad value, and reporting them one restart at a time is tedious.
type env struct {
	errs []error
}

func (e *env) str(key, def string) string {
	if v, ok := os.LookupEnv(envPrefix + key); ok && v != "" {
		return v
	}
	return def
}

func (e *env) int(key string, def int) int {
	v, ok := os.LookupEnv(envPrefix + key)
	if !ok || v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		e.fail(key, v, "integer")
		return def
	}
	return n
}

func (e *env) float(key string, def float64) float64 {
	v, ok := os.LookupEnv(envPrefix + key)
	if !ok || v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		e.fail(key, v, "number")
		return def
	}
	return f
}

func (e *env) bytes(key string, def int64) int64 {
	v, ok := os.LookupEnv(envPrefix + key)
	if !ok || v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		e.fail(key, v, "byte count")
		return def
	}
	return n
}

func (e *env) duration(key string, def time.Duration) time.Duration {
	v, ok := os.LookupEnv(envPrefix + key)
	if !ok || v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		e.fail(key, v, `duration (e.g. "30s", "15m")`)
		return def
	}
	return d
}

func (e *env) fail(key, value, want string) {
	e.errs = append(e.errs, fmt.Errorf("%s%s=%q: not a valid %s", envPrefix, key, value, want))
}

func (e *env) err() error { return errors.Join(e.errs...) }
