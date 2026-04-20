package config

import "os"

type Config struct {
	Port        string
	DatabaseURL string
	Source      string
	AuthBearer  string
	BasicUser   string
	BasicPass   string
	ClusterName string // NUEVO: default para labels.cluster si no viene
	AppVersion  string
	TimeZone    string
}

func FromEnv() Config {
	return Config{
		Port:        getenv("PORT", "8080"),
		DatabaseURL: must("DATABASE_URL"),
		Source:      getenv("SOURCE", "alertmanager"),
		AuthBearer:  getenv("AUTH_BEARER", ""),
		BasicUser:   getenv("AUTH_BASIC_USER", ""),
		BasicPass:   getenv("AUTH_BASIC_PASS", ""),
		ClusterName: getenv("CLUSTER_NAME", ""), // NUEVO
		AppVersion:  getenv("APP_VERSION", "dev"),
		TimeZone:    getenv("APP_TIMEZONE", "America/Argentina/Buenos_Aires"),
	}
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func must(k string) string {
	v := os.Getenv(k)
	if v == "" {
		panic("missing env " + k)
	}
	return v
}
