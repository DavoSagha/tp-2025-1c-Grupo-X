// io.go
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
)

type Config struct {
	Ip_kernel   string `json:"ip_kernel"`
	Port_kernel int    `json:"port_kernel"`
	Port_io     int    `json:"port_io"`
	Ip_io       string `json:"ip_io"`
	Log_level   string `json:"log_level"`
}

type Post struct {
	Name    string `json:"name"`
	Ip_io   string `json:"ip_io"`
	Port_io int    `json:"port_io"`
}

const (
	LevelTrace = slog.Level(-8)
	LevelDebug = slog.Level(-4)
	LevelWarn  = slog.Level(4)
	LevelError = slog.Level(8)
	LevelInfo  = slog.Level(0)
)

func LoadConfig(path string) (Config, error) {
	var config Config
	file, err := os.Open(path)
	if err != nil {
		return config, err
	}
	defer file.Close()

	decoder := json.NewDecoder(file)
	err = decoder.Decode(&config)
	return config, err
}

func getLogLevel(config Config) slog.Level {
	switch config.Log_level {
	case "TRACE":
		return LevelTrace
	case "DEBUG":
		return LevelDebug
	case "WARN":
		return LevelWarn
	case "ERROR":
		return LevelError
	default:
		return LevelInfo
	}
}

func main() {
	// Creamos logger
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	// Recibimos config
	config, err := LoadConfig("config.json")
	if err != nil {
		slog.Error("Error loading config", "error", err)
		return
	}

	// Establecemos log level
	slog.SetLogLoggerLevel(getLogLevel(config))

	// Recibimos el nombre del dispositivo IO
	if len(os.Args[1:]) == 0 {
		slog.Error("Hay que especificar el nombre", "error", errors.New("El nombre no fue especificado"))
		return
	}
	name := os.Args[1]

	// Hacemos handshake con Kernel
	kernelURL := fmt.Sprintf("http://%s:%d", config.Ip_kernel, config.Port_kernel)
	p := new(Post)
	p.Name = name
	p.Ip_io = config.Ip_io
	p.Port_io = config.Port_io
	b, err := json.Marshal(p)
	if err != nil {
		slog.Error("Error al serializar a JSON desde el tipo de estructura Go nativo", "error", err)
		return
	}
	body := bytes.NewBuffer(b)
	slog.Info("Realizando handshake con Kernel...")
	resp, err := http.Post(kernelURL, "application/json; charset=utf-8", body)
	if err != nil {
		slog.Error("Error al hacer POST request a Kernel", "error", err)
		return
	}
	defer resp.Body.Close()
	slog.Info("Handshake con Kernel fue realizado exitosamente")

	// Establecemos funcion para manejar peticiones
	http.HandleFunc("/handlePeticion", handleRequest)

	// Iniciamos el servidor
	slog.Info("Iniciando servidor de IO con el nombre "+name+"...", "puerto", config.Port_io)
	err = http.ListenAndServe(":"+strconv.Itoa(config.Port_io), nil)
	if err != nil {
		slog.Error("Error al iniciar el servidor de IO", "error", err)
		return
	}
}

func handleRequest(w http.ResponseWriter, r *http.Request) {
	// TODO
}
