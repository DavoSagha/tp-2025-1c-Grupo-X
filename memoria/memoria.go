package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
)

// Estructura para procesos en memoria
type Proceso struct {
	PID    int      `json:"pid"`
	Codigo []string `json:"codigo"`
	Tamano int      `json:"tamano"`
}

var procesos = make(map[int]Proceso)

// Carga un archivo de pseudocódigo y lo guarda en procesos
func cargarArchivo(pid int, filename string) {
	ruta := "../utils/pseudocodigos/" + filename
	data, err := os.ReadFile(ruta)
	if err != nil {
		log.Fatalf("Error leyendo archivo %s: %v", filename, err)
	}
	instrucciones := strings.Split(strings.TrimSpace(string(data)), "\n")
	proceso := Proceso{
		PID:    pid,
		Codigo: instrucciones,
		Tamano: len(instrucciones), // o tamaño real si tenés otro dato
	}
	procesos[pid] = proceso
}

func main() {
	// Carga los archivos que tengas que manejar (modificá con tus PIDs y archivos)
	//cargarArchivo(1, "proceso_1.txt")
	//cargarArchivo(2, "proceso_2.txt")

	http.HandleFunc("/cargar_proceso", cargarProcesoHandler) // para agregar procesos nuevos en ejecución
	http.HandleFunc("/instruccion", instruccionHandler)      // devuelve instrucción puntual
	http.HandleFunc("/espacio_libre", espacioLibreHandler)   // devuelve espacio libre mock

	fmt.Println("Servidor Memoria escuchando en :8001")
	log.Fatal(http.ListenAndServe(":8001", nil))
}

func cargarProcesoHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Método no permitido", http.StatusMethodNotAllowed)
		return
	}

	var p Proceso
	err := json.NewDecoder(r.Body).Decode(&p)
	if err != nil {
		http.Error(w, "JSON inválido", http.StatusBadRequest)
		return
	}

	procesos[p.PID] = p
	w.WriteHeader(http.StatusCreated)
	fmt.Fprintf(w, "Proceso %d cargado", p.PID)
}

// GET /instruccion?pid=1&indice=3
func instruccionHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Método no permitido", http.StatusMethodNotAllowed)
		return
	}

	pidStr := r.URL.Query().Get("pid")
	indiceStr := r.URL.Query().Get("indice")

	pid, err := strconv.Atoi(pidStr)
	if err != nil {
		http.Error(w, "pid inválido", http.StatusBadRequest)
		return
	}
	indice, err := strconv.Atoi(indiceStr)
	if err != nil {
		http.Error(w, "indice inválido", http.StatusBadRequest)
		return
	}

	proceso, ok := procesos[pid]
	if !ok {
		http.Error(w, "Proceso no encontrado", http.StatusNotFound)
		return
	}

	if indice < 0 || indice >= len(proceso.Codigo) {
		http.Error(w, "Indice fuera de rango", http.StatusBadRequest)
		return
	}

	// Devolver la instrucción en JSON por si necesitás más info después
	resp := struct {
		Instruccion string `json:"instruccion"`
	}{
		Instruccion: proceso.Codigo[indice],
	}

	json.NewEncoder(w).Encode(resp)
}

func espacioLibreHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Método no permitido", http.StatusMethodNotAllowed)
		return
	}

	resp := struct {
		EspacioLibre int `json:"espacio_libre"`
	}{
		//Mock de memoria libre
		EspacioLibre: 512 * 1024 * 1024, // 512 MB fijo
	}

	json.NewEncoder(w).Encode(resp)
}

// memoria.go

/*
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


*/
