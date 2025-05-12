package main

import (
	"encoding/json"
	"net/http"
	"os"

	"log/slog"
)

type Proceso struct {
	PID int `json:"pid"`
	PC  int `json:"pc"`
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	http.HandleFunc("/execute", handleExecute)
	http.HandleFunc("/dispatch", handleDispatch)
	http.HandleFunc("/interrupt", handleInterrupt)

	slog.Info("Servidor de CPU iniciado", "puerto", 8003)
	err := http.ListenAndServe(":8003", nil)
	if err != nil {
		slog.Error("Error al iniciar el servidor de CPU", "error", err)
	}
}

func handleExecute(w http.ResponseWriter, r *http.Request) {
	slog.Info("CPU: ejecutando instrucción", "metodo", r.Method, "path", r.URL.Path)
	w.Write([]byte("CPU: ejecutando instrucción..."))
}

func handleDispatch(w http.ResponseWriter, r *http.Request) {
	var proceso Proceso
	if err := json.NewDecoder(r.Body).Decode(&proceso); err != nil {
		slog.Error("Error al recibir proceso", "error", err)
		http.Error(w, "Error en formato de proceso", http.StatusBadRequest)
		return
	}
	slog.Info("Proceso recibido", "PID", proceso.PID, "PC", proceso.PC)

	// Acá llamarías a tu ciclo de ejecución con el proceso
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("Proceso recibido OK"))
}

func handleInterrupt(w http.ResponseWriter, r *http.Request) {
	slog.Info("Interrupción recibida")
	w.Write([]byte("CPU: Interrupción procesada"))
}
