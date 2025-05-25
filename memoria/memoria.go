package main

import (
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Estructura para procesos en memoria
type Proceso struct {
	PID    int      `json:"pid"`
	Codigo []string `json:"codigo"`
	Tamano int      `json:"tamano"`
}

type Config struct {
	PortMemory     int    `json:"port_memory"`
	IpMemory       string `json:"ip_memory"`
	MemorySize     int    `json:"memory_size"`
	PageSize       int    `json:"page_size"`
	EntriesPerPage int    `json:"entries_per_page"`
	NumberOfLevels int    `json:"number_of_levels"`
	MemoryDelay    int    `json:"memory_delay"`
	SwapfilePath   string `json:"swapfile_path"`
	SwapDelay      int    `json:"swap_delay"`
	Log_level      string `json:"log_level"`
	DumpPath       string `json:"dump_path"`
	ScriptsPath    string `json:"scripts_path"`
}

var procesos = make(map[int]Proceso)
var configMem Config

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

func main() {
	// Carga los archivos que tengas que manejar (modificá con tus PIDs y archivos)
	//cargarArchivo(1, "proceso_1.txt")
	//cargarArchivo(2, "proceso_2.txt")

	logFile, err := os.OpenFile("memoria.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0666)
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
	conf, err := LoadConfig("config.json")
	if err != nil {
		slog.Error("Error loading config", "error", err)
		return
	}
	configMem = conf

	// Establecemos log level
	slog.SetLogLoggerLevel(getLogLevel(configMem))

	http.HandleFunc("/cargar_proceso", cargarProcesoHandler) // para agregar procesos nuevos en ejecución
	http.HandleFunc("/instruccion", instruccionHandler)      // devuelve instrucción puntual
	http.HandleFunc("/espacio_libre", espacioLibreHandler)   // devuelve espacio libre mock
	http.HandleFunc("/finalizar", finalizarHandler)          // finaliza un proceso
	http.HandleFunc("/dump_memory", dumpMemory)              // finaliza un proceso

	fmt.Println("Servidor Memoria escuchando en :8001")
	log.Fatal(http.ListenAndServe(":8001", nil))
}

func dumpMemory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Método no permitido", http.StatusMethodNotAllowed)
		return
	}

	pidStr := r.URL.Query().Get("pid")
	if pidStr == "" {
		http.Error(w, "Falta el parámetro pid", http.StatusBadRequest)
		slog.Error("Falta el parámetro pid")
		return
	}
	pid, err := strconv.Atoi(pidStr)
	if err != nil {
		http.Error(w, "PID inválido", http.StatusBadRequest)
		slog.Error("PID inválido", "valor", pidStr)
		return
	}

	proceso, ok := procesos[pid]
	if !ok {
		http.Error(w, "Proceso no encontrado", http.StatusNotFound)
		slog.Error("Proceso no encontrado", "PID", pid)
		return
	}

	slog.Info("DUMP_MEMORY solicitado", "PID", pid, "Tamaño", proceso.Tamano)
	var buffer strings.Builder
	for i, linea := range proceso.Codigo {
		slog.Debug("Instrucción", "PID", pid, "Índice", i, "Código", linea)
		buffer.WriteString(fmt.Sprintf("[%d] %s\n", i, linea))
	}

	err = realizarDump(pid, []byte(buffer.String()), configMem.DumpPath)
	if err != nil {
		slog.Error("Error al guardar dump", "PID", pid, "error", err)
		http.Error(w, "Error al guardar el dump", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("Dump de memoria generado correctamente\n"))
}

func realizarDump(pid int, memoria []byte, pathDumps string) error {
	err := os.MkdirAll(pathDumps, os.ModePerm)
	if err != nil {
		return fmt.Errorf("no se pudo crear directorio dump: %w", err)
	}

	timestamp := time.Now().Format("20060102-150405")
	fileName := fmt.Sprintf("%d-%s.dmp", pid, timestamp)
	fullPath := filepath.Join(pathDumps, fileName)

	file, err := os.Create(fullPath)
	if err != nil {
		return fmt.Errorf("no se pudo crear archivo dump: %w", err)
	}
	defer file.Close()

	_, err = file.Write(memoria)
	if err != nil {
		return fmt.Errorf("error al escribir en archivo dump: %w", err)
	}

	return nil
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

func finalizarHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "Método no permitido", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		PID int `json:"pid"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "JSON inválido", http.StatusBadRequest)
		return
	}

	err := liberarRecursosProceso(req.PID)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error al liberar proceso: %v", err), http.StatusInternalServerError)
		return
	}

	slog.Info("Proceso finalizado exitosamente", "PID", req.PID)
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("Proceso finalizado"))
}

func liberarRecursosProceso(pid int) error {
	/*// Eliminar tablas
	  delete(tablasPrimerNivel, pid)
	  delete(tablasSegundoNivel, pid)

	  // Liberar frames
	  if frames, ok := framesAsignados[pid]; ok {
	      for _, f := range frames {
	          bitmapFrames[f] = false
	      }
	      delete(framesAsignados, pid)
	  }
	*/
	return nil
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
