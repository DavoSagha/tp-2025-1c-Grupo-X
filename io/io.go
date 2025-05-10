// io.go
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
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
	// Abrimos archivo de logs
	logFile, err := os.Create("io.log")
	if err != nil {
		log.Fatal("Error al abrir archivo de logs")
		os.Exit(1)
	}
	defer logFile.Close()

	// Creamos logger
	logger := slog.New(slog.NewTextHandler(logFile, nil))
	slog.SetDefault(logger)

	// Recibimos config
	config, err := LoadConfig("config.json")
	if err != nil {
		slog.Error("## Error al cargar config", "error", err)
		os.Exit(1)
	}

	// Establecemos el nivel de log
	slog.SetLogLoggerLevel(getLogLevel(config))

	// Recibimos el nombre
	if len(os.Args[1:]) == 0 {
		log.Printf("## Hay que especificar el nombre")
		os.Exit(1)
	}
	name := os.Args[1]

	// Hacemos handshake con Kernel
	p := new(RequestToKernel)
	p.Name = name
	p.Ip_io = config.Ip_io
	p.Port_io = config.Port_io
	b, err := json.Marshal(p)
	if err != nil {
		log.Printf("## Error al serializar a JSON desde el tipo de estructura Go nativo")
		os.Exit(1)
	}
	body := bytes.NewBuffer(b)
	log.Printf("## Realizamos handshake con Kernel")
	resp, err := http.Post(fmt.Sprintf("http://%s:%d", config.Ip_kernel, config.Port_kernel), "application/json; charset=utf-8", body)
	if err != nil {
		log.Printf("## Error al hacer handshake con Kernel")
		os.Exit(1)
	}
	defer resp.Body.Close()
	log.Printf("## Handshake con Kernel fue realizado exitosamente")

	// Establecemos una funcion para manejar peticiones
	http.HandleFunc("/handlePeticion", iniciarIO)

	// Iniciamos el servidor
	log.Printf("## Iniciamos servidor de IO con el nombre: %s, puerto: %d", name, config.Port_io)
	err = http.ListenAndServe(":"+strconv.Itoa(config.Port_io), nil)
	if err != nil {
		log.Printf("## Error al iniciar el servidor de IO")
		os.Exit(1)
	}
}

func iniciarIO(w http.ResponseWriter, r *http.Request) {
	// Verificamos que el metodo de request is POST
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		log.Printf("## Error al recibir una peticion de Kernel")
		return
	}

	// Recibimos request body
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Error reading request body", http.StatusBadRequest)
		log.Printf("## Error al recibir request body de Kernel")
		return
	}
	defer r.Body.Close()

	// Convertimos JSON data en go struct
	var data RequestFromKernel
	err = json.Unmarshal(body, &data)
	if err != nil {
		http.Error(w, "Error unmarshaling JSON", http.StatusBadRequest)
		log.Printf("## Error unmarshaling JSON")
		return
	}

	// Manejamos la petición
	log.Printf("## PID: %d - Inicio de IO - Tiempo: %d sec", data.PID, data.Time)
	time.Sleep(time.Duration(data.Time * 1000000000))
	log.Printf("## PID: %d - Fin de IO", data.PID)

	// Informamos al Kernel que finalizó la solicitud de I/O
	w.WriteHeader(http.StatusOK)
}
