// kernel.go
package main

import (
	"log/slog"
	"net/http"
	"os"
)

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
	slog.Info("Kernel: creando proceso", "metodo", r.Method, "path", r.URL.Path)
	w.Write([]byte("Kernel: creando proceso..."))
}

func handleSchedule(w http.ResponseWriter, r *http.Request) {
	slog.Info("Kernel: planificando procesos", "metodo", r.Method, "path", r.URL.Path)
	w.Write([]byte("Kernel: planificando procesos..."))
}


