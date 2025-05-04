// kernel.go
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Ip_memory               string  `json:"ip_memory"`
	Port_memory             int     `json:"port_memory"`
	Ip_kernel               string  `json:"ip_kernel"`
	Port_kernel             int     `json:"port_kernel"`
	Scheduler_algorithm     string  `json:"scheduler_algorithm"`
	Alpha                   float32 `json:"alpha"`
	Ready_ingress_algorithm string  `json:"ready_ingress_algorithm"`
	Initial_estimate        int     `json:"initial_estimate"`
	Suspension_time         int     `json:"suspension_time"`
	Log_level               string  `json:"log_level"`
}

type PCB struct {
	PID            int
	State          string   // NEW, READY, EXEC, etc.
	BurstEstimate  float64  // Estimación de Ráfaga para SJF
	ProgramCounter int      // Index actual de Instrucción
	CodePath       string   // Ruta al archivo de Pseudocódigo que extraemos del request
	Instructions   []string // Instrucciones recibidas en el archivo de pseudocódigo
	MemorySize     int      // Cantidad de páginas requeridas en memoria que extraemos del request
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

// VARIABLES GLOBALES
var processes []*PCB
var nextPID = 1

func main() {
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

	http.HandleFunc("/createProcess", handleCreateProcess)
	http.HandleFunc("/schedule", handleSchedule)

	slog.Info("Servidor de Kernel iniciado", "puerto", 8001)
	// Iniciamos el servidor
	slog.Info("Iniciando servidor puerto", strconv.Itoa(config.Port_kernel))
	err = http.ListenAndServe(":"+strconv.Itoa(config.Port_kernel), nil)
	if err != nil {
		slog.Error("Error al iniciar el servidor de Kernel", "error", err)
	}
}

func handleCreateProcess(w http.ResponseWriter, r *http.Request) {
	//LOGS INICIALES

	slog.Info("Kernel: creando proceso", "metodo", r.Method, "path", r.URL.Path)
	w.Write([]byte("Kernel: creando proceso...\n"))

	//EXTRACCIÓN DE PARÁMETROS

	//Obtiene el path del archivo de pseudocodigo con las instrucciones
	path := r.URL.Query().Get("path")
	//Obtiene el tamaño en páginas de memoria del proceso a ejecutar
	sizeStr := r.URL.Query().Get("size")
	//Valida si el path y el size están vacíos o no existen
	if path == "" || sizeStr == "" {
		http.Error(w, "Falta path o size", http.StatusBadRequest)
		return
	}
	//Convierte el size a int y valida si es mayor a 0
	size, err := strconv.Atoi(sizeStr)
	if err != nil || size <= 0 {
		http.Error(w, "Parámetro size inválido (debe ser un entero > 0)", http.StatusBadRequest)
		return
	}

	instructions, err := readInstructions(path)
	if err != nil {
		slog.Error("Error leyendo pseudocódigo", "err", err)
		http.Error(w, "No se pudo leer el pseudocódigo", 500)
		return
	}

	pcb := &PCB{
		PID:            nextPID,
		State:          "NEW",
		BurstEstimate:  0,
		ProgramCounter: 0,
		CodePath:       path,
		Instructions:   instructions,
		MemorySize:     size,
	}

	processes = append(processes, pcb)
	slog.Info("Proceso creado", "PID", pcb.PID, "path", path, "size", size)
	nextPID++

	w.Write([]byte(fmt.Sprintf("Proceso %d creado con tamaño %d en NEW\n", pcb.PID, size)))
	w.Write([]byte(fmt.Sprintf("%+v\n", pcb)))

}

func handleSchedule(w http.ResponseWriter, r *http.Request) {
	slog.Info("Kernel: planificando procesos", "metodo", r.Method, "path", r.URL.Path)
	w.Write([]byte("Kernel: planificando procesos..."))
}

func readInstructions(path string) ([]string, error) {
	var instructions []string

	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	//El scanner lee el archivo línea por línea
	scanner := bufio.NewScanner(file)
	//Por cada línea del archivo
	for scanner.Scan() {
		//Quita los espacios de alrededor y copia la línea
		row := strings.TrimSpace(scanner.Text())
		if row != "" {
			//Suma la instrucción al array de instrucciones
			instructions = append(instructions, row)
		}
	}

	return instructions, scanner.Err()
}
