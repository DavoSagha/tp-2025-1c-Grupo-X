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
	"time"
)

// ------------------
// Config
type Config struct {
	IpMemory       string `json:"ip_memory"`
	PortMemory     int    `json:"port_memory"`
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

var config Config

func cargarConfig(path string) (Config, error) {
	var c Config
	data, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(data, &c)
	return c, err
}

// ------------------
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

// ------------------
// MEMORIA
var memoria []byte
var paginasPorPID map[int]*TablaPaginas

type InstruccionesPorPID map[int][]string

var instrucciones InstruccionesPorPID = make(map[int][]string)

type Pagina struct {
	Marco      int  // número de marco en RAM o -1 si está en SWAP
	Presente   bool // en memoria o en disco
	Modificada bool
	Usada      bool
}

type TablaPaginas struct {
	PID     int
	Paginas []Pagina
}

func inicializarMemoria() {
	memoria = make([]byte, config.MemorySize)
	paginasPorPID = make(map[int]*TablaPaginas)
}

func crearArchivoSwap(pid int, numPaginas int) error {
	swapSize := config.PageSize * numPaginas
	swapPath := fmt.Sprintf("%s/%d.swap", config.SwapfilePath, pid)
	swapData := make([]byte, swapSize)
	return os.WriteFile(swapPath, swapData, 0644)
}

// ------------------
// APIs
type LeerRequest struct {
	PID       int `json:"pid"`
	Direccion int `json:"direccion"`
}
type EscribirRequest struct {
	PID       int  `json:"pid"`
	Direccion int  `json:"direccion"`
	Valor     byte `json:"valor"`
}

func leerMemoria(pid int, direccion int) (byte, error) {
	tabla, ok := paginasPorPID[pid]
	if !ok {
		return 0, fmt.Errorf("PID no encontrado")
	}
	nroPagina := direccion / config.PageSize
	offset := direccion % config.PageSize

	if nroPagina >= len(tabla.Paginas) {
		return 0, fmt.Errorf("Página fuera de rango")
	}
	pagina := tabla.Paginas[nroPagina]
	if !pagina.Presente {
		// simular traer de swap si querés
		return 0, fmt.Errorf("Página no presente en memoria")
	}
	dirFisica := pagina.Marco*config.PageSize + offset
	return memoria[dirFisica], nil
}

func escribirMemoria(pid int, direccion int, valor byte) error {
	time.Sleep(time.Duration(config.MemoryDelay) * time.Millisecond)

	tabla, ok := paginasPorPID[pid]
	if !ok {
		return fmt.Errorf("PID no encontrado")
	}
	pag := direccion / config.PageSize
	off := direccion % config.PageSize
	if pag >= len(tabla.Paginas) {
		return fmt.Errorf("Página inválida")
	}
	pagina := &tabla.Paginas[pag]
	if !pagina.Presente {
		return fmt.Errorf("Página no está en memoria")
	}
	fisica := pagina.Marco*config.PageSize + off
	memoria[fisica] = valor
	pagina.Modificada = true
	return nil
}

func realizarDump(pid int) error {
	tabla, ok := paginasPorPID[pid]
	if !ok {
		return fmt.Errorf("PID no encontrado")
	}
	timestamp := time.Now().Format("20060102_150405")
	filename := fmt.Sprintf("%s/%d-%s.dmp", config.DumpPath, pid, timestamp)
	f, err := os.Create(filename)
	if err != nil {
		return err
	}
	defer f.Close()

	for _, p := range tabla.Paginas {
		if p.Presente {
			start := p.Marco * config.PageSize
			end := start + config.PageSize
			if end > len(memoria) {
				end = len(memoria)
			}
			f.Write(memoria[start:end])
		}
	}
	return nil
}

// APIs
func handleLeer(w http.ResponseWriter, r *http.Request) {
	var req LeerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "request inválido", http.StatusBadRequest)
		return
	}
	mem, ok := memoriaPorPID[req.PID]
	if !ok || req.Direccion >= len(mem) {
		http.Error(w, "PID o dirección inválida", http.StatusBadRequest)
		return
	}

	valor := mem[req.Direccion]
	json.NewEncoder(w).Encode(map[string]byte{"valor": valor})
}
func handleCrearProceso(w http.ResponseWriter, r *http.Request) {
	var req CrearProcesoRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Request inválido", http.StatusBadRequest)
		return
	}
	memoriaPorPID[req.PID] = make([]byte, req.Tam)
	log.Printf("Proceso %d creado con %d bytes de memoria", req.PID, req.Tam)
	w.WriteHeader(http.StatusOK)
}
func handleEscribir(w http.ResponseWriter, r *http.Request) {
	var req EscribirRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Request inválido", http.StatusBadRequest)
		return
	}

	mem, ok := memoriaPorPID[req.PID]
	if !ok || req.Direccion >= len(mem) {
		http.Error(w, "PID o dirección inválida", http.StatusBadRequest)
		return
	}

	mem[req.Direccion] = req.Valor
	log.Printf("Escrito valor %d en PID %d, dirección %d", req.Valor, req.PID, req.Direccion)
	w.WriteHeader(http.StatusOK)
}
func handleDump(w http.ResponseWriter, r *http.Request) {
	var req DumpRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Request inválido", http.StatusBadRequest)
		return
	}

	mem, ok := memoriaPorPID[req.PID]
	if !ok {
		http.Error(w, "PID no encontrado", http.StatusBadRequest)
		return
	}

	timestamp := time.Now().Format("20060102-150405")
	filename := filepath.Join(config.DumpPath, strconv.Itoa(req.PID)+"-"+timestamp+".dmp")

	if err := os.WriteFile(filename, mem, 0644); err != nil {
		http.Error(w, "Error escribiendo archivo dump", http.StatusInternalServerError)
		return
	}

	log.Printf("Dump realizado para PID %d en %s", req.PID, filename)
	w.WriteHeader(http.StatusOK)
}

func main() {

	//APIs
	http.HandleFunc("/leer", handleLeer)
	http.HandleFunc("/escribir", handleEscribir)
	http.HandleFunc("/crearProceso", handleCrearProceso)
	http.HandleFunc("/realizarDump", handleDump)

	log.Println("Servidor Memoria escuchando en :8001")
	err := http.ListenAndServe(":8001", nil)
	if err != nil {
		log.Fatal("Error al iniciar el servidor:", err)
	}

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
	config, err := cargarConfig("config.json")
	if err != nil {
		slog.Error("Error loading config", "error", err)
		return
	}

	// Establecemos el nivel de log
	slog.SetLogLoggerLevel(getLogLevel(config))

	/*
		inicializarMemoria()

		err = crearProceso(1, 4)
		if err != nil {
			log.Fatal("Error creando proceso:", err)
		}

		// Simular escritura y dump
		_ = escribirMemoria(1, 0, 42)
		_ = realizarDump(1)*/
}

// REVISAR
// REVISAR
// REVISAR
// REVISAR
// REVISAR
// REVISAR
// REVISAR
// REVISAR

/*
func crearProceso(pid int, cantidadPaginas int) error {
	tabla := &TablaPaginas{
		PID:     pid,
		Paginas: make([]Pagina, cantidadPaginas),
	}
	paginasPorPID[pid] = tabla
	return crearArchivoSwap(pid, cantidadPaginas)
}

// Estructura para procesos en memoria
type Proceso struct {
	PID    int      `json:"pid"`
	Codigo []string `json:"codigo"`
	Tamano int      `json:"tamano"`
}

var procesos = make(map[int]Proceso)

var memoriaPorPID = make(map[int][]byte)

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

func realizarDump(pid int, memoria []byte, pathDumps string) error {
	// Asegurarse de que el path exista
	err := os.MkdirAll(pathDumps, os.ModePerm)
	if err != nil {
		return fmt.Errorf("no se pudo crear directorio dump: %w", err)
	}

	// Timestamp: YYYYMMDD-HHMMSS
	timestamp := time.Now().Format("20060102-150405")

	// Nombre del archivo
	fileName := fmt.Sprintf("%d-%s.dmp", pid, timestamp)
	fullPath := filepath.Join(pathDumps, fileName)

	// Crear archivo y escribir memoria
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
	tamano := 1024 // tamaño de la memoria del proceso en bytes

	asignarMemoria(p.PID, tamano)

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
	// Eliminar tablas
	  delete(tablasPrimerNivel, pid)
	  delete(tablasSegundoNivel, pid)

	  // Liberar frames
	  if frames, ok := framesAsignados[pid]; ok {
	      for _, f := range frames {
	          bitmapFrames[f] = false
	      }
	      delete(framesAsignados, pid)
	  }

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

func DumpHandler(w http.ResponseWriter, r *http.Request) {
	// Solo permitir método GET o POST
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "Método no permitido", http.StatusMethodNotAllowed)
		return
	}

	// Obtener el PID desde query param: ?pid=123
	pidStr := r.URL.Query().Get("pid")
	if pidStr == "" {
		http.Error(w, "Falta el parámetro 'pid'", http.StatusBadRequest)
		return
	}

	pid, err := strconv.Atoi(pidStr)
	if err != nil {
		http.Error(w, "PID inválido", http.StatusBadRequest)
		return
	}

	memoria, existe := memoriaPorPID[pid]
	if !existe {
		http.Error(w, "PID no encontrado", http.StatusNotFound)
		slog.Error("PID no encontrado en memoria", "pid", pid)
		return
	}

	err = realizarDump(pid, memoria, configMem.DumpPath)
	if err != nil {
		slog.Error("Error realizando dump", "pid", pid, "error", err)
		http.Error(w, "Error realizando dump", http.StatusInternalServerError)
		return
	}

	slog.Info("Dump realizado con éxito", "pid", pid)
	fmt.Fprintf(w, "Dump realizado con éxito para PID %d\n", pid)
}

func asignarMemoria(pid int, size int) {
	memoria := make([]byte, size)
	memoriaPorPID[pid] = memoria
	slog.Info("Memoria asignada", "pid", pid, "size", size)
}

func main() {
	// Carga los archivos que tengas que manejar (modificá con tus PIDs y archivos)
	//cargarArchivo(1, "proceso_1.txt")
	//cargarArchivo(2, "proceso_2.txt")

	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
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
	http.HandleFunc("/realizarDump", DumpHandler)            // finaliza un proceso

	fmt.Println("Servidor Memoria escuchando en :8001")
	log.Fatal(http.ListenAndServe(":8001", nil))
}

// REVISAR
*/
