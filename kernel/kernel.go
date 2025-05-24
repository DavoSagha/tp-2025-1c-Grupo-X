// kernel.go

package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"time"
)

var colaBloqueadosIO map[string]*IoReqQueue
var dispositivosIO map[string]*DispositivoIO

// Alli se guardan todos los dispositivos IO

// CONFIG KERNEL
var configKer ConfigKernel

const (
	LevelTrace = slog.Level(-8)
	LevelDebug = slog.Level(-4)
	LevelWarn  = slog.Level(4)
	LevelError = slog.Level(8)
	LevelInfo  = slog.Level(0)
)

type ConfigKernel struct {
	Ip_memory               string  `json:"ip_memory"`
	Port_memory             int     `json:"port_memory"`
	Ip_kernel               string  `json:"ip_kernel"`
	Port_kernel             int     `json:"port_kernel"`
	Ip_cpu                  string  `json:"ip_cpu"`
	Port_cpu                int     `json:"port_cpu"`
	Scheduler_algorithm     string  `json:"scheduler_algorithm"`
	Alpha                   float32 `json:"alpha"`
	Ready_ingress_algorithm string  `json:"ready_ingress_algorithm"`
	Initial_estimate        int     `json:"initial_estimate"`
	Suspension_time         int     `json:"suspension_time"`
	Log_level               string  `json:"log_level"`
}

func LoadConfig(path string) (ConfigKernel, error) {
	var config ConfigKernel
	file, err := os.Open(path)
	if err != nil {
		return config, err
	}
	defer file.Close()

	decoder := json.NewDecoder(file)
	err = decoder.Decode(&config)
	return config, err
}

// CONFIG LOGGER
func getLogLevel(config ConfigKernel) slog.Level {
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

// ---------- PROCESOS --------------
// PROCESOS
var nextPID = 1
var processes []*PCB
var colaNew = CreatePCBQueue()
var colaReady = CreatePCBQueue()
var colaExec = CreatePCBQueue() // Aunque solo tenga uno, por diseño uniforme
var colaBlocked = CreatePCBQueue()
var colaSuspBlocked = CreatePCBQueue()
var colaExit = CreatePCBQueue()

// ESTADOS DE UN PROCESO
const (
	StatusNew         string = "NEW"
	StatusReady       string = "READY"
	StatusExec        string = "EXEC"
	StatusBlocked     string = "BLOCKED"
	StatusSuspBlocked string = "SUSP_BLOCKED"
	StatusSuspReady   string = "SUSP_READY"
	StatusExit        string = "EXIT"
)

// DEFINICIÓN DE PCB
type PCB struct {
	PID              int
	Status           string             // NEW, READY, EXEC, etc.
	StatusMetrics    map[string]int     //Listado de estados y cuántas veces pasó el proceso por ellos
	TimeMetrics      map[string]float64 //Listado de estados y cuánto tiempo en ms permaneció el proceso en ellos
	LastStatusChange int64              //El momento del último cambio de estado, usado para medir cuanto tiempo estuve en el estado
	BurstEstimate    float64            // Estimación de Ráfaga para SJF
	ProgramCounter   int                // Index actual de Instrucción
	Filename         string             // Ruta al archivo de Pseudocódigo que extraemos del request
	MemorySize       int                // Cantidad de páginas requeridas en memoria que extraemos del request
	PagesTableNumber int                // Número de la tabla de páginas que devuelve Memoria al inicializar el proceso
}

// CREAR PROCESO
func createProcess(filename string, size int) *PCB {
	//Acá faltaría la llamada a Memoria para inicializarlo (Confirmar si hay espacio, Reservarlo, y obtener la tabla de páginas)

	pcb := &PCB{
		PID:              nextPID,
		Status:           StatusNew,
		LastStatusChange: 0,
		StatusMetrics:    make(map[string]int),
		TimeMetrics:      make(map[string]float64),
		BurstEstimate:    0,
		ProgramCounter:   0,
		Filename:         filename,
		MemorySize:       size,
		PagesTableNumber: -1}

	processes = append(processes, pcb)

	//Creación de Proceso: “## (<PID>) Se crea el proceso - Estado: NEW”
	slog.Info("Creación de Proceso: ## ", pcb.PID, "Se crea el proceso - Estado: ", pcb.Status)

	slog.Info("Proceso creado", "PID", pcb.PID, "filename", filename, "size", size)

	nextPID++

	return pcb
}

// CAMBIAR ESTADO DE PROCESO
func (pcb *PCB) ChangeProcessStatus(nuevoEstado string) {
	now := time.Now().UnixMilli()

	// Si no es la primera vez (es decir, tiene un estado anterior)
	if pcb.LastStatusChange != 0 {
		duracion := float64(now - pcb.LastStatusChange) // milisegundos
		pcb.TimeMetrics[pcb.Status] += duracion
	}
	//Cambio de Estado: “## (<PID>) Pasa del estado <ESTADO_ANTERIOR> al estado <ESTADO_ACTUAL>”
	slog.Info("Cambio de estado: ##", pcb.PID, "Pasa del estado ", pcb.Status, "al estado ", nuevoEstado)

	slog.Info("Cambio de estado",
		"PID", pcb.PID,
		"estado_anterior", pcb.Status,
		"nuevo_estado", nuevoEstado,
		"veces_en_estado_anterior", pcb.StatusMetrics[pcb.Status],
		"tiempo_en_estado_anterior_ms", fmt.Sprintf("%.2f", pcb.TimeMetrics[pcb.Status]),
	)

	// Actualiza métricas de estado
	pcb.StatusMetrics[nuevoEstado]++
	pcb.Status = nuevoEstado
	pcb.LastStatusChange = now
}

/*
func ejecutarProceso(pid int, pc int) {

	slog.Info("Dispatch hacia CPU", "PID", pid, "PC", pc)

	url := fmt.Sprintf("http://%s:%d/dispatch", configKer.Ip_cpu, configKer.Port_cpu)

	// Armamos el JSON del cuerpo
	payload := map[string]int{
		"pid": pid,
		"pc":  pc,
	}
	jsonData, err := json.Marshal(payload)
	if err != nil {
		slog.Error("Error al serializar JSON para dispatch", "PID", pid, "error", err)
		finalizarProceso(processes[pid-1])
		return
	}

	// Enviamos el request
	resp, err := http.Post(url, "application/json", bytes.NewBuffer(jsonData))
	if err != nil || resp.StatusCode != http.StatusOK {
		slog.Error("Error al enviar a CPU", "PID", pid, "error", err)
		finalizarProceso(processes[pid-1])
		return
	}
	processes[pid-1].ChangeProcessStatus("EXEC")
	colaExec.Enqueue(processes[pid-1])
	slog.Info("Enviado correctamente a CPU", "PID", pid)

}
func crearProcesoYEncolar(pid int, nombre string, tamanio int) {

	createdPCB := createProcess(nombre, tamanio)
	slog.Info("Se crea un nuevo proceso", "PID", createdPCB.PID, "estado", "NEW")
	colaNew.Enqueue(createdPCB)

	if consultarMemoria(createdPCB) {
		createdPCB.CambiarEstado("READY")
		colaReady.Enqueue(createdPCB)
	}

	//w.Write([]byte(fmt.Sprintf("Proceso %d creado con tamaño %d en NEW\n", createdPCB.PID, size)))
}
func finalizarProceso(pcb *PCB) {
	// Fin de Proceso: “## (<PID>) - Finaliza el proceso”

	slog.Info("Finalizando proceso", "PID", pcb.PID)

	// Mandamos a memoria que libere recursos
	data := map[string]int{"pid": pcb.PID}
	jsonData, _ := json.Marshal(data)

	url := fmt.Sprintf("http://%s:%d/finalizar", configKer.Ip_memory, configKer.Port_memory)
	resp, err := http.Post(url, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		slog.Error("Error al finalizar proceso en Memoria", "error", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		pcb.CambiarEstado("EXIT")
		colaExit.Enqueue(pcb)
		slog.Info("Proceso finalizado",
			"PID", pcb.PID,
			"Métricas de Estados", pcb.StateMetrics,
			"Tiempos por Estado (ms)", pcb.TimeMetrics)
	} else {
		slog.Warn("Memoria no respondió correctamente", "code", resp.StatusCode)
	}

	// Ahora sí: pasar otro proceso de NEW a READY
	if colaSuspBlocked.IsEmpty() {
		intentarInicializarSiguiente()
	}
	if !colaReady.IsEmpty() {
		slog.Info("Cantidad de registros en ColaReady antes", "cant", colaReady.Length())
		siguiente := colaReady.Dequeue()
		slog.Info("Cantidad de registros en ColaReady desp", "cant", colaReady.Length())
		ejecutarProceso(siguiente.PID, siguiente.ProgramCounter)
	}
}
func intentarInicializarSiguiente() {
	if colaNew.IsEmpty() {
		slog.Info("No hay procesos esperando en NEW")
		return
	}

	sigo := true
	for !colaNew.IsEmpty() && sigo {
		siguiente := colaNew.Dequeue()
		if consultarMemoria(siguiente) {
			siguiente.CambiarEstado("READY")
			colaReady.Enqueue(siguiente)
			slog.Info("Proceso movido a READY", "PID", siguiente.PID)
		} else {
			// Si Memoria aún no tiene lugar, volvemos a ponerlo en NEW, encolamos al frente de la cola
			colaNew.EnqueueFront(siguiente)
			sigo = false
			slog.Warn("No se pudo inicializar proceso por falta de memoria", "PID", siguiente.PID)
		}
	}
}
func inicializarProcesoEnMemoria(pcb *PCB) bool {

	ruta := "../utils/pseudocodigos/" + pcb.Filename
	data, err := os.ReadFile(ruta)
	if err != nil {
		slog.Error("Error leyendo pseudocódigo", "err", err)
		return false
	}

	instrucciones := strings.Split(strings.TrimSpace(string(data)), "\n")

	payload := struct {
		PID    int      `json:"pid"`
		Codigo []string `json:"codigo"`
		Tamano int      `json:"tamano"`
	}{
		PID:    pcb.PID,
		Codigo: instrucciones,
		Tamano: pcb.MemorySize}

	b, err := json.Marshal(payload)
	if err != nil {
		slog.Error("Error al serializar PCB:", "error", err)
		return false
	}

	body := bytes.NewBuffer(b)
	slog.Info("## Realizamos handshake con Memoria")
	url := fmt.Sprintf("http://%s:%d/cargar_proceso", configKer.Ip_memory, configKer.Port_memory)
	resp, err := http.Post(url, "application/json", body)
	slog.Info("Enviando proceso a Memoria:", "PID", pcb.PID)
	if err != nil {
		slog.Info("## Error al hacer handshake con Memoria", "error", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		fmt.Printf("Fallo al inicializar. Código: %d\n", resp.StatusCode)
		return false
	}

	slog.Info("Proceso inicializado correctamente en Memoria")
	return true

}
*/

// COLAS
// TYPE DE COLA PCB
type PCBQueue struct {
	items []*PCB
}

// CREAR COLA DE PCB
func CreatePCBQueue() *PCBQueue {
	return &PCBQueue{items: []*PCB{}}
}

// ENCOLAR
func (q *PCBQueue) Enqueue(pcb *PCB) {
	q.items = append(q.items, pcb)
}

// ENCOLAR DESDE EL FRENTE
func (q *PCBQueue) EnqueueFront(pcb *PCB) {
	q.items = append([]*PCB{pcb}, q.items...)
}

// DESENCOLAR
func (q *PCBQueue) Dequeue() *PCB {
	if len(q.items) == 0 {
		return nil
	}
	first := q.items[0]
	q.items = q.items[1:]
	return first
}

// ELEGIR ELEMENTO DE LA COLA
func (q *PCBQueue) Peek() *PCB {
	if len(q.items) == 0 {
		return nil
	}
	return q.items[0]
}

// CHEQUEAR COLA VACÍA
func (q *PCBQueue) IsEmpty() bool {
	return len(q.items) == 0
}

// CHEQUEAR LARGO DE COLA
func (q *PCBQueue) Length() int {
	return len(q.items)
}

/*
type Syscall struct {
	PID    int      `json:"pid"`
	Params []string `json:"params"`
}
*/

type IoReq struct {
	PID  int
	time int
}
type IoReqQueue struct {
	items []*IoReq
}

// IO ENTRADA/SALIDA
type DispositivoIO struct {
	Name  string
	State string // "DISPONIBLE" o "OCUPADO"
	Ip    string
	Port  int
}
type RequestFromIO struct {
	Name    string `json:"name"`
	Ip_io   string `json:"ip_io"`
	Port_io int    `json:"port_io"`
}

func existeDispositivo(nombre string) bool {
	_, existe := dispositivosIO[nombre]
	return existe
}

/*



func (q *IoReqQueue) Enqueue(ioReq *IoReq) {
	q.items = append(q.items, ioReq)
}

func (q *IoReqQueue) Dequeue() *IoReq {
	if len(q.items) == 0 {
		return nil
	}
	first := q.items[0]
	q.items = q.items[1:]
	return first
}
func (q *IoReqQueue) Peek() *IoReq {
	if len(q.items) == 0 {
		return nil
	}
	return q.items[0]
}
func (q *IoReqQueue) IsEmpty() bool {
	return len(q.items) == 0
}
func (q *IoReqQueue) Length() int {
	return len(q.items)
}
func NewIoqueue() *IoReqQueue {
	return &IoReqQueue{items: []*IoReq{}}
	// Crea una nueva cola de peticiones de IO
}
func manejarRespuestaDeIo(pid int, nombreIO string, resp *http.Response) {
	processes[pid-1].CambiarEstado("READY")
	colaReady.Enqueue(processes[pid-1])
	if colaExec.IsEmpty() {
		colaReady.Dequeue()
		ejecutarProceso(processes[pid-1].PID, processes[pid-1].ProgramCounter)
	}
	colaBloqueadosIO[nombreIO].Dequeue()
	if !colaBloqueadosIO[nombreIO].IsEmpty() {
		manejarIO(colaBloqueadosIO[nombreIO].Peek().PID, nombreIO, colaBloqueadosIO[nombreIO].Peek().time)
	}
	resp.Body.Close()
}
func manejarIO(pid int, nombreIO string, tiempo int) {
	dispositivosIO[nombreIO].State = "OCUPADO"
	ip := dispositivosIO[nombreIO].Ip
	puerto := dispositivosIO[nombreIO].Port
	jsonReq, err := json.Marshal(map[string]interface{}{"time": tiempo, "pid": pid})
	if err != nil {
		slog.Error("Error al serializar JSON para IO", "PID", pid, "error", err)
		return
	}
	url := fmt.Sprintf("http://%s:%d/io", ip, puerto)
	resp, err := http.Post(url, "application/json; charset=utf-8", bytes.NewBuffer(jsonReq))
	if err != nil {
		slog.Error("Error al hacer POST to IO: ", "PID", pid, "error", err)
		return
	}
	defer manejarRespuestaDeIo(pid, nombreIO, resp)
}

func realizarDump(pid int) {

	colaExec.Dequeue()
	processes[pid-1].CambiarEstado("BLOCKED")
	colaBlocked.Enqueue(processes[pid-1])

	url := fmt.Sprintf("http://%s:%d/dump_memory %d", configKer.Ip_memory, configKer.Port_memory, pid)
	resp, err := http.Get(url)
	if err != nil || resp.StatusCode != http.StatusOK {
		slog.Error("Error al pedir DUMP_MEMORY", "PID", pid, "error", err)
		finalizarProceso(processes[pid-1])
		return
	}

	colaBlocked.Dequeue()
	processes[pid-1].CambiarEstado("READY")
	processes[pid-1].ProgramCounter++
	colaReady.Enqueue(processes[pid-1])
	slog.Info("Cantidad de registros en ColaReady antes", "cant", colaReady.Length())
	siguiente := colaReady.Dequeue()
	slog.Info("Cantidad de registros en ColaReady desp", "cant", colaReady.Length())
	ejecutarProceso(siguiente.PID, siguiente.ProgramCounter)
}
*/

// APIs
/*
func handleSyscall(w http.ResponseWriter, r *http.Request) {

	// Extraer nombre de syscall desde el path
	syscallName := strings.TrimPrefix(r.URL.Path, "/syscall/")

	slog.Info("Syscall recibida", "syscall", syscallName)
	// Parsear el body
	var syscall Syscall
	if err := json.NewDecoder(r.Body).Decode(&syscall); err != nil {
		slog.Error("JSON Invalido", "error", err)
		http.Error(w, "JSON inválido", http.StatusBadRequest)
		return
	}

	switch syscallName {
	case "IO":
		if len(syscall.Params) < 3 {
			slog.Error("Faltan parametros para IO, se esperan [PC,nombreDispositivo, tiempo]")
			return
		}
		nombreDispositivo := strings.TrimSpace(syscall.Params[1])
		if nombreDispositivo == "" {
			slog.Error("Nombre de dispositivo vacio", "PID", syscall.PID)
			finalizarProceso(processes[syscall.PID-1])
			return
		}

		if !existeDispositivo(nombreDispositivo) {
			slog.Error("Dispositivo no existe", "PID", syscall.PID, "dispositivo", nombreDispositivo)
			finalizarProceso(processes[syscall.PID-1])
			return
		}

		t, err := strconv.Atoi(syscall.Params[2])
		if err != nil || t <= 0 {
			slog.Error("Tiempo inválido para IO", "PID", syscall.PID, "tiempo", syscall.Params[2])
			finalizarProceso(processes[syscall.PID-1])
			return
		}
		colaExec.Dequeue() //Ver de cambiar cuando se trabaje con varios CPU
		pc, err := strconv.Atoi(syscall.Params[0])
		if err != nil {
			slog.Error("PC inválido", "valor", syscall.Params[0])
			return
		}
		processes[syscall.PID-1].ProgramCounter = pc + 1 //Actualizo ProgramCounter

		processes[syscall.PID-1].ChangeProcessStatus("BLOCKED")
		if colaBloqueadosIO[nombreDispositivo] == nil {
			colaBloqueadosIO[nombreDispositivo] = NewIoqueue()
		}
		colaBloqueadosIO[nombreDispositivo].Enqueue(&IoReq{PID: syscall.PID, time: t})
		slog.Info("Encolado en cola de bloqueados del dispositvo "+nombreDispositivo, "PID", syscall.PID)
		slog.Info("Datos del dispositivo ", "estado", dispositivosIO[nombreDispositivo])
		slog.Info("Cantidad de registros en ColaReady antes", "cant", colaReady.Length())
		siguiente := colaReady.Dequeue()
		ejecutarProceso(siguiente.PID, siguiente.ProgramCounter)

		if dispositivosIO[nombreDispositivo].State == "DISPONIBLE" {
			manejarIO(syscall.PID, nombreDispositivo, t)
		}
	case "INIT_PROC":
		slog.Info("Syscall INIT_PROC recibida")
		colaExec.Dequeue() //Ver de cambiar cuando se trabaje con varios CPU
		if len(syscall.Params) < 3 {
			slog.Info("Faltan parámetros para INIT_PROC, se esperan [PC,nombreArchivo, tamanio]")
			return
		}
		nombreArchivo := strings.TrimSpace(syscall.Params[1])
		if nombreArchivo == "" {
			slog.Error("Nombre de archivo vacio")
			return
		}

		tamanio, err := strconv.Atoi(syscall.Params[2])
		if err != nil || tamanio <= 0 {
			slog.Error("Tamanioo invalido", "tamanio", syscall.Params[2])
			return
		}

		crearProcesoYEncolar(syscall.PID, nombreArchivo, tamanio)

	case "DUMP_MEMORY":
		pc, err := strconv.Atoi(syscall.Params[0])
		if err != nil {
			slog.Error("PC inválido", "valor", syscall.Params[0])
			return
		}
		processes[syscall.PID-1].ProgramCounter = pc //Actualizo ProgramCounter
		realizarDump(syscall.PID)

	case "EXIT":
		colaExec.Dequeue() //Ver de cambiar cuando se trabaje con varios CPU
		finalizarProceso(processes[syscall.PID-1])
	}

}
func handleSchedule(w http.ResponseWriter, r *http.Request) {
	slog.Info("Kernel: planificando procesos", "metodo", r.Method)
	w.Write([]byte("Kernel: planificando procesos..."))
}*/

func handleIO(w http.ResponseWriter, r *http.Request) {
	slog.Info("Kernel: Recibimos un handshake de IO")

	decoder := json.NewDecoder(r.Body)
	var data RequestFromIO
	err := decoder.Decode(&data)
	if err != nil {
		slog.Error("Kernel: Error al recibir el handshake de IO", "error", err)
		panic(err)
	}

	// Si todavia no tenemos dispositivo con este nombre
	if !existeDispositivo(data.Name) {
		dispositivosIO[data.Name] = &DispositivoIO{
			Name:  data.Name,
			Ip:    data.Ip_io,
			Port:  data.Port_io,
			State: "DISPONIBLE",
		}
		slog.Info("Kernel: Nuevo dispositivo de IO fue conectado exitosamente", "nombre", data.Name, "ip", data.Ip_io, "puerto", data.Port_io)
	} else {
		slog.Error("Kernel: Nuevo dispositivo de IO no fue conectado ya que existe uno con el mismo nombre")
	}

	w.WriteHeader(http.StatusOK)
}

func main() {
	// <-- REGION: DEFINICIÓN DE LOGGER CON ARCHIVO
	// Abrir archivo de log (crea si no existe, agrega al final si existe)
	logFile, err := os.OpenFile("kernel.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0666)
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
	configKer = conf
	// Establecemos log level
	slog.SetLogLoggerLevel(getLogLevel(configKer))
	// --> END REGION: DEFINICIÓN DE LOGGER CON ARCHIVO

	dispositivosIO = make(map[string]*DispositivoIO)

	// <-- REGION: DEFINICIÓN DE HANDLERS DE APIs
	//	http.HandleFunc("/syscall/", handleSyscall)
	// Interno para debugging/testing
	//	http.HandleFunc("/schedule", handleSchedule)
	// Manejar handshake de IO
	http.HandleFunc("/handleIoRequest", handleIO)
	// --> END REGION: DEFINICIÓN DE HANDLERS DE APIs

	//Leemos argumentos iniciales
	initialFilename := os.Args[1]
	initialSize, err := strconv.Atoi(os.Args[2])
	if err != nil {
		slog.Error("Invalid size:", "size", os.Args[2])
		return
	}

	dispositivosIO = map[string]*DispositivoIO{}

	// CORUTINA DE INICIO DE SERVER
	slog.Info("Starting server on port", "port", strconv.Itoa(configKer.Port_kernel))
	go func() {
		err = http.ListenAndServe(":"+strconv.Itoa(configKer.Port_kernel), nil)
		if err != nil {
			slog.Error("Error listening kernel server", "error", err)
		}
	}()
	//err = http.ListenAndServe(":"+strconv.Itoa(configKer.Port_kernel), nil)
	slog.Info("Kernel server started", "puerto", strconv.Itoa(configKer.Port_kernel))

	fmt.Scanln()

	//Creación de Proceso Inicial
	initialPCB := createProcess(initialFilename, initialSize)
	slog.Info("Se crea un nuevo proceso", "PID:", initialPCB.PID, "Estado:", initialPCB.Status)
	colaNew.Enqueue(initialPCB)
	/*if inicializarProcesoEnMemoria(initialPCB) {
		initialPCB.ChangeProcessStatus(StatusReady)
		colaReady.Enqueue(initialPCB)
		colaNew.Dequeue()
		// NO SE ESTÁ CHEQUEANDO QUE SEA EL ÚNICO Y ESTAMOS DESENCOLANDO UNO QUE PUEDE NO SER INITIALPCB

		//siguiente := colaReady.Dequeue()
		//slog.Info("Cantidad de registros en ColaReady desp", "cant", colaReady.Length())
		//ejecutarProceso(siguiente.PID, siguiente.ProgramCounter)
		//fmt.Scanln()
	}
	*/
	// dispositivosIO = map[string]*DispositivoIO{}
	// colaBloqueadosIO = make(map[string]*IoReqQueue)

}
