// cpu.go
package main

import (
	"log/slog"
	"net/http"
	"os"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	http.HandleFunc("/execute", handleExecute)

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


