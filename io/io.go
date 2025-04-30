// io.go
package main

import (
	"log/slog"
	"net/http"
	"os"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	http.HandleFunc("/readDevice", handleReadDevice)
	http.HandleFunc("/writeDevice", handleWriteDevice)

	slog.Info("Servidor de IO iniciado", "puerto", 8002)
	err := http.ListenAndServe(":8002", nil)
	if err != nil {
		slog.Error("Error al iniciar el servidor de IO", "error", err)
	}
}

func handleReadDevice(w http.ResponseWriter, r *http.Request) {
	slog.Info("IO: leyendo desde dispositivo", "metodo", r.Method, "path", r.URL.Path)
	w.Write([]byte("IO: leyendo desde dispositivo..."))
}

func handleWriteDevice(w http.ResponseWriter, r *http.Request) {
	slog.Info("IO: escribiendo en dispositivo", "metodo", r.Method, "path", r.URL.Path)
	w.Write([]byte("IO: escribiendo en dispositivo..."))
}


