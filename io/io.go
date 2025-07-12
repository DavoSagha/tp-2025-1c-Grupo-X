// io.go
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// --------------------------------------------------------------------------
// LOGGER
const (
	LevelTrace = slog.Level(-8)
	LevelDebug = slog.Level(-4)
	LevelWarn  = slog.Level(4)
	LevelError = slog.Level(8)
	LevelInfo  = slog.Level(0)
)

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

// --------------------------------------------------------------------------
// CONFIG
type Config struct {
	Ip_kernel   string `json:"ip_kernel"`
	Port_kernel int    `json:"port_kernel"`
	Port_io     int    `json:"port_io"`
	Ip_io       string `json:"ip_io"`
	Log_level   string `json:"log_level"`
}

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

var configIO Config

// --------------------------------------------------------------------------
// APIs
type RequestToKernel struct {
	Name    string `json:"name"`
	Ip_io   string `json:"ip_io"`
	Port_io int    `json:"port_io"`
}

type RequestFromKernel struct {
	Time int `json:"time"`
	PID  int `json:"pid"`
}

func handleRequest(w http.ResponseWriter, r *http.Request) {
	// Verificamos que el metodo de request is POST

	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		slog.Error("Error al recibir una peticion de Kernel", "error", http.StatusMethodNotAllowed)
		return
	}

	// Recibimos request body
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Error reading request body", http.StatusBadRequest)
		slog.Error("Error al recibir request body de Kernel ", "error", http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	// Convertimos JSON data en go struct
	var data RequestFromKernel
	err = json.Unmarshal(body, &data)
	if err != nil {
		http.Error(w, "Error unmarshaling JSON", http.StatusBadRequest)
		slog.Error("Error unmarshaling JSON", "error", http.StatusBadRequest)
		return
	}

	slog.Info(fmt.Sprintf("## PID: %d - Inicio de IO - Tiempo: %d", data.PID, data.Time))

	// Iniciamos un usleep
	time.Sleep(time.Duration(data.Time) * time.Millisecond)

	// Enviamos la respuesta
	slog.Info(fmt.Sprintf("## PID: %d - Fin de IO", data.PID))

	responseMessage := "Request was realized successfully"
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(responseMessage))
}

func finalizarInstancia(nombre string, puerto int) {
	kernelURL := fmt.Sprintf("http://%s:%d/FinIO", configIO.Ip_kernel, configIO.Port_kernel)
	p := new(RequestToKernel)
	p.Name = nombre
	p.Ip_io = configIO.Ip_io
	p.Port_io = puerto
	b, err := json.Marshal(p)
	if err != nil {
		slog.Error("Error al serializar a JSON desde el tipo de estructura Go nativo", "error", err)
		return
	}
	body := bytes.NewBuffer(b)
	resp, err := http.Post(kernelURL, "application/json; charset=utf-8", body)
	if err != nil {
		slog.Error("Error al hacer POST request a Kernel", "error", err)
		return
	}
	defer resp.Body.Close()
}

// --------------------------------------------------------------------------
// MAIN
func main() {
	logFile, err := os.OpenFile("io.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0666)
	if err != nil {
		panic("Cannot open log file: " + err.Error())
	}
	defer logFile.Close()
	// Crear un handler que escriba en el archivo
	handler := slog.NewTextHandler(logFile, &slog.HandlerOptions{
		Level: slog.LevelInfo, // Puedes cambiar a LevelDebug, etc.
	})
	// Establecer el logger por defecto con el handler creado
	logger := slog.New(handler)
	slog.SetDefault(logger)

	// Recibimos config
	config, err := LoadConfig("config.json")
	if err != nil {
		slog.Error("Error loading config", "error", err)
		return
	}
	configIO = config

	// Establecemos el nivel de log
	slog.SetLogLoggerLevel(getLogLevel(config))

	// Hacemos handshake con Kernel
	kernelURL := fmt.Sprintf("http://%s:%d/handlePeticion", config.Ip_kernel, config.Port_kernel)
	p := new(RequestToKernel)
	name := flag.String("name", "", "nombre del dispositivo")
	puerto := flag.Int("puerto", 0, "Puerto donde escucha esta instancia de IO")
	flag.Parse()

	if *puerto == 0 || *name == "" {
		slog.Error("Faltan argumentos obligatorios", "name", *name, "puerto", *puerto)
		os.Exit(1)
	}

	p.Name = *name
	p.Ip_io = config.Ip_io
	p.Port_io = *puerto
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

	// Establecemos una funcion para manejar peticiones
	http.HandleFunc("/io", handleRequest)

	// Manejo de señales SIGINT y SIGTERM
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		sig := <-sigs
		slog.Info(fmt.Sprintf("## PID: %d - Fin de IO por señal: %s", os.Getpid(), sig))
		os.Exit(0)
	}()

	// Iniciamos el servidor
	go func() {

		addr := fmt.Sprintf(":%d", *puerto)
		err = http.ListenAndServe(addr, nil)
		if err != nil {
			slog.Error("Error al iniciar el servidor de IO", "error", err)
			return
		}
	}()
	slog.Info("servidor de IO iniciado con el nombre "+*name+"...", "puerto", *puerto)
	fmt.Scanln()

	finalizarInstancia(*name, *puerto)

}
