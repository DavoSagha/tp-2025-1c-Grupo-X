// io.go
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"time"
)

type Config struct {
	Ip_kernel   string `json:"ip_kernel"`
	Port_kernel int    `json:"port_kernel"`
	Port_io     int    `json:"port_io"`
	Ip_io       string `json:"ip_io"`
	Log_level   string `json:"log_level"`
}

type RequestToKernel struct {
	Name    string `json:"name"`
	Ip_io   string `json:"ip_io"`
	Port_io int    `json:"port_io"`
}

type RequestFromKernel struct {
	Time int `json:"time"`
	PID  int `json:"pid"`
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
		slog.Error("## Error al cargar config", "error", err)
		return
	}

	// Establecemos el nivel de log
	slog.SetLogLoggerLevel(getLogLevel(config))

	// Recibimos el nombre
	if len(os.Args[1:]) == 0 {
		slog.Error("## Hay que especificar el nombre", "error", errors.New("El nombre no fue especificado"))
		return
	}
	name := os.Args[1]

	// Hacemos handshake con Kernel
	p := new(RequestToKernel)
	p.Name = name
	p.Ip_io = config.Ip_io
	p.Port_io = config.Port_io
	b, err := json.Marshal(p)
	if err != nil {
		slog.Error("## Error al serializar a JSON desde el tipo de estructura Go nativo", "error", err)
		return
	}
	body := bytes.NewBuffer(b)
	slog.Info("## Realizamos handshake con Kernel")
	resp, err := http.Post(fmt.Sprintf("http://%s:%d", config.Ip_kernel, config.Port_kernel), "application/json; charset=utf-8", body)
	if err != nil {
		slog.Error("## Error al hacer handshake con Kernel", "error", err)
		return
	}
	defer resp.Body.Close()
	slog.Info("## Handshake con Kernel fue realizado exitosamente")

	// Establecemos una funcion para manejar peticiones
	http.HandleFunc("/iniciarIO", iniciarIO)

	// Iniciamos el servidor
	slog.Info(fmt.Sprintf("## Iniciamos servidor de IO con el nombre %s", name), "puerto", config.Port_io)
	err = http.ListenAndServe(":"+strconv.Itoa(config.Port_io), nil)
	if err != nil {
		slog.Error("## Error al iniciar el servidor de IO", "error", err)
		return
	}
}

func iniciarIO(w http.ResponseWriter, r *http.Request) {
	// Verificamos que el metodo de request is POST
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		slog.Error("## Error al recibir una peticion de Kernel", "error", http.StatusMethodNotAllowed)
		return
	}

	// Recibimos request body
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Error reading request body", http.StatusBadRequest)
		slog.Error("## Error al recibir request body de Kernel ", "error", http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	// Convertimos JSON data en go struct
	var data RequestFromKernel
	err = json.Unmarshal(body, &data)
	if err != nil {
		http.Error(w, "Error unmarshaling JSON", http.StatusBadRequest)
		slog.Error("## Error unmarshaling JSON", "error", http.StatusBadRequest)
		return
	}

	// Manejamos la petición
	slog.Info(fmt.Sprintf("## PID: %d - Inicio de IO - Tiempo: %d sec", data.PID, data.Time))
	time.Sleep(time.Duration(data.Time * 1000000000))
	slog.Info(fmt.Sprintf("## PID: %d - Fin de IO", data.PID))

	// Informamos al Kernel que finalizó la solicitud de I/O
	w.WriteHeader(http.StatusOK)
}
