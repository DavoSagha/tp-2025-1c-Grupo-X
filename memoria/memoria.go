// memoria.go
package main

import (
	"log/slog"
	"net/http"
	"os"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	http.HandleFunc("/read", handleRead)
	http.HandleFunc("/write", handleWrite)

	slog.Info("Servidor de Memoria iniciado", "puerto", 8000)
	err := http.ListenAndServe(":8000", nil)
	if err != nil {
		slog.Error("Error al iniciar el servidor de Memoria", "error", err)
	}
}

func handleRead(w http.ResponseWriter, r *http.Request) {
	slog.Info("Memoria: leyendo datos", "metodo", r.Method, "path", r.URL.Path)
	w.Write([]byte("Memoria: leyendo datos..."))
}

func handleWrite(w http.ResponseWriter, r *http.Request) {
	slog.Info("Memoria: escribiendo datos", "metodo", r.Method, "path", r.URL.Path)
	w.Write([]byte("Memoria: escribiendo datos..."))
}


