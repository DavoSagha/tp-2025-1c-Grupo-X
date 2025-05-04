// kernel.go
package main

import (
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"fmt"
	"bufio"
	"strings"
)

type PCB struct {
	PID             int     
	State           string   // NEW, READY, EXEC, etc.
	BurstEstimate   float64  // Estimación de Ráfaga para SJF
	ProgramCounter  int      // Index actual de Instrucción
	CodePath        string   // Ruta al archivo de Pseudocódigo que extraemos del request
	Instructions    []string // Instrucciones recibidas en el archivo de pseudocódigo
	MemorySize      int      // Cantidad de páginas requeridas en memoria que extraemos del request
}

// VARIABLES GLOBALES
var processes []*PCB
var nextPID = 1

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	http.HandleFunc("/createProcess", handleCreateProcess)
	http.HandleFunc("/schedule", handleSchedule)

	slog.Info("Servidor de Kernel iniciado", "puerto", 8001)
	err := http.ListenAndServe(":8001", nil)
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


