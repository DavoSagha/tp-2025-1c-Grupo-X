// kernel.go
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// VARIABLES GLOBALES
// var logger *slog.Logger
var colaBloqueadosIO map[string]*IoReqFromCpuQueue
var dispositivosIO map[string][]*DispositivoIO // Alli se guardan todos los dispositivos IO
// var CPUsDisponibles []CPUInfo

var CPUsDisponibles map[int]*CPUInfo

var ProcesoXCpu = make(map[int]int)
var mutexCPUs sync.Mutex
var configKer Config
var processes []*PCB
var nextPID = 1
var colaNew = NewPCBQueue()
var colaReady = NewPCBQueue()
var colaExec = NewPCBQueue() // Aunque solo tenga uno, por diseño uniforme
var colaBlocked = NewPCBQueue()
var colaSuspBlocked = NewPCBQueue()
var colaSuspReady = NewPCBQueue()
var colaExit = NewPCBQueue()

// --------------------------------------------------------------------------
// CONFIG
type Config struct {
	Ip_memory               string  `json:"ip_memory"`
	Port_memory             int     `json:"port_memory"`
	Ip_kernel               string  `json:"ip_kernel"`
	Port_kernel             int     `json:"port_kernel"`
	Ip_cpu                  string  `json:"ip_cpu"`
	Port_cpu                int     `json:"port_cpu"`
	Scheduler_algorithm     string  `json:"scheduler_algorithm"`
	Alpha                   float64 `json:"alpha"`
	Ready_ingress_algorithm string  `json:"ready_ingress_algorithm"`
	Initial_estimate        float64 `json:"initial_estimate"`
	Suspension_time         int     `json:"suspension_time"`
	Log_level               string  `json:"log_level"`
}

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

// --------------------------------------------------------------------------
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

// --------------------------------------------------------------------------
// PROCESOS
type PCB struct {
	PID              int
	CurrentState     string             // NEW, READY, EXEC, etc.
	StateMetrics     map[string]int     //Listado de estados y cuántas veces pasó el proceso por ellos
	TimeMetrics      map[string]float64 //Listado de estados y cuánto tiempo en ms permaneció el proceso en ellos
	LastStateChange  int64              //El momento del último cambio de estado, usado para medir cuanto tiempo estuve en el estado
	InitialBurst     int64              // Ráfaga inicial calculada al entrar en EXEC para SJF
	BurstEstimate    float64            // Estimación de Ráfaga para SJF
	LastBurst        float64            // Última ráfaga real para SJF
	ProgramCounter   int                // Index actual de Instrucción
	Filename         string             // Ruta al archivo de Pseudocódigo que extraemos del request
	MemorySize       int                // Cantidad de páginas requeridas en memoria que extraemos del request
	PagesTableNumber int                // Número de la tabla de páginas que devuelve Memoria al inicializar el proceso
}
type Syscall struct {
	PID    int      `json:"pid"`
	Params []string `json:"params"`
}

type DispositivoIO struct {
	Name  string
	State string // "DISPONIBLE" o "OCUPADO"
	Ip    string
	Port  int
	Pid   int
}

type HandshakeReqFromIo struct {
	Name    string `json:"name"`
	Ip_io   string `json:"ip_io"`
	Port_io int    `json:"port_io"`
}

type IoReqFromCpu struct {
	PID  int
	time int
}

type IoReqFromCpuQueue struct {
	items []*IoReqFromCpu
}

type CPUInfo struct {
	ID      int
	Puerto  int
	IP      string
	Ocupada bool
}

func (q *IoReqFromCpuQueue) Enqueue(IoReqFromCpu *IoReqFromCpu) {
	q.items = append(q.items, IoReqFromCpu)
}
func (q *IoReqFromCpuQueue) Dequeue() *IoReqFromCpu {
	if len(q.items) == 0 {
		return nil
	}
	first := q.items[0]
	q.items = q.items[1:]
	return first
}
func (q *IoReqFromCpuQueue) Peek() *IoReqFromCpu {
	if len(q.items) == 0 {
		return nil
	}
	return q.items[0]
}
func (q *IoReqFromCpuQueue) IsEmpty() bool {
	return len(q.items) == 0
}
func (q *IoReqFromCpuQueue) Length() int {
	return len(q.items)
}

// Crea una nueva cola de peticiones de IO
func NewIoqueue() *IoReqFromCpuQueue {
	return &IoReqFromCpuQueue{items: []*IoReqFromCpu{}}
}

type PCBQueue struct {
	items []*PCB
}

// Crea una nueva cola de procesos
func NewPCBQueue() *PCBQueue {
	return &PCBQueue{items: []*PCB{}}
}

func crearProcesoYEncolar(pid int, nombre string, tamanio int) {
	createdPCB := createProcess(nombre, tamanio)
	slog.Info("Se crea un nuevo proceso", "PID", createdPCB.PID, "estado", "NEW")
	colaNew.Enqueue(createdPCB)

	if consultarMemoria(createdPCB) {
		colaNew.Dequeue()
		pasarAready(createdPCB)
	}
}

func createProcess(filename string, size int) *PCB {
	//Acá faltaría la llamada a Memoria para inicializarlo (Confirmar si hay espacio, Reservarlo, y obtener la tabla de páginas)

	pcb := &PCB{
		PID:              nextPID,
		CurrentState:     "NEW",
		LastStateChange:  0,
		StateMetrics:     make(map[string]int),
		TimeMetrics:      make(map[string]float64),
		BurstEstimate:    configKer.Initial_estimate,
		ProgramCounter:   0,
		Filename:         filename,
		MemorySize:       size,
		PagesTableNumber: -1}

	processes = append(processes, pcb)

	slog.Info(fmt.Sprintf("## %d Se crea el proceso - Estado: NEW", pcb.PID))

	//slog.Info("Proceso creado", "PID", pcb.PID, "filename", filename, "size", size)
	nextPID++

	return pcb
}

func (q *PCBQueue) Enqueue(pcb *PCB) {
	q.items = append(q.items, pcb)
}

func (q *PCBQueue) Dequeue() *PCB {
	if len(q.items) == 0 {
		return nil
	}
	first := q.items[0]
	q.items = q.items[1:]
	return first
}

func (q *PCBQueue) Peek() *PCB {
	if len(q.items) == 0 {
		return nil
	}
	return q.items[0]
}

func (q *PCBQueue) IsEmpty() bool {
	return len(q.items) == 0
}

func (q *PCBQueue) Length() int {
	return len(q.items)
}

func (q *PCBQueue) EliminarPorID(pid int) bool {
	for i, p := range q.items {
		if p.PID == pid {
			// Remover de la cola
			q.items = append(q.items[:i], q.items[i+1:]...)
			return true
		}
	}
	return false // No se encontró el proceso
}

func (q *PCBQueue) EnqueueFront(pcb *PCB) {
	q.items = append([]*PCB{pcb}, q.items...)
}

func intentarInicializarSiguiente() {
	if !colaSuspReady.IsEmpty() {
		inicializarCola(colaSuspReady, true)
	}
	if !colaNew.IsEmpty() {
		inicializarCola(colaNew, false)
	}
	if colaNew.IsEmpty() && colaSuspReady.IsEmpty() {
		slog.Info("No hay procesos para inicializar")
	}
}

func inicializarCola(cola *PCBQueue, suspendido bool) {
	sigo := true
	var siguiente *PCB
	for !cola.IsEmpty() && sigo {
		if configKer.Ready_ingress_algorithm == "FIFO" {
			siguiente = cola.Dequeue()
		} else {
			ordenarReadyPorTamanio(cola)
			/*minIndex := 0
			siguiente = cola.items[0]
			for i, p := range cola.items[1:] {
				if p.MemorySize < siguiente.MemorySize {
					siguiente = p
					minIndex = i + 1
				}
			}
			cola.items = append(cola.items[:minIndex], cola.items[minIndex+1:]...)*/
			siguiente = cola.Dequeue()
		}
		if suspendido {
			if desSuspenderProceso(siguiente) {
				pasarAready(siguiente)
				slog.Info("Proceso movido a READY de suspendedREADY", "PID", siguiente.PID)
			} else {
				// Si Memoria aún no tiene lugar, volvemos a ponerlo en NEW, encolamos al frente de la cola
				cola.EnqueueFront(siguiente)
				sigo = false
				slog.Warn("No se pudo inicializar proceso por falta de memoria", "PID", siguiente.PID)
			}
		} else {
			if consultarMemoria(siguiente) {
				pasarAready(siguiente)
				slog.Info("Proceso movido a READY", "PID", siguiente.PID)
			} else {
				// Si Memoria aún no tiene lugar, volvemos a ponerlo en NEW, encolamos al frente de la cola
				cola.EnqueueFront(siguiente)
				sigo = false
				slog.Warn("No se pudo inicializar proceso por falta de memoria", "PID", siguiente.PID)
			}
		}
	}
}

func (pcb *PCB) CambiarEstado(nuevoEstado string) {
	now := time.Now().UnixMilli()

	// Si no es la primera vez (es decir, tiene un estado anterior)
	if pcb.LastStateChange != 0 {
		duracion := float64(now - pcb.LastStateChange) // milisegundos
		pcb.TimeMetrics[pcb.CurrentState] += duracion
	}
	/*slog.Info("Cambio de estado",
		"PID", pcb.PID,
		"estado_anterior", pcb.CurrentState,
		"nuevo_estado", nuevoEstado,
		"veces_en_estado_anterior", pcb.StateMetrics[pcb.CurrentState],
		"tiempo_en_estado_anterior_ms", fmt.Sprintf("%.2f", pcb.TimeMetrics[pcb.CurrentState]),
	)*/
	slog.Info(fmt.Sprintf("## %d Pasa del estado %s al estado %s", pcb.PID, pcb.CurrentState, nuevoEstado))

	// Actualiza métricas de estado
	pcb.StateMetrics[nuevoEstado]++
	pcb.CurrentState = nuevoEstado
	pcb.LastStateChange = now
}

func existeDispositivo(nombre string) bool {
	_, existe := dispositivosIO[nombre]
	return existe
}

// --------------------------------------------------------------------------
// APIs
func handleSyscall(w http.ResponseWriter, r *http.Request) {

	// Extraer nombre de syscall desde el path
	syscallName := strings.TrimPrefix(r.URL.Path, "/syscall/")

	// Parsear el body
	var syscall Syscall
	if err := json.NewDecoder(r.Body).Decode(&syscall); err != nil {
		slog.Error("JSON Invalido", "error", err)
		http.Error(w, "JSON inválido", http.StatusBadRequest)
		return
	}

	slog.Info(fmt.Sprintf("## %d - Solicitó syscall: %s", syscall.PID, syscallName))

	switch syscallName {
	case "IO":
		if len(syscall.Params) < 3 {
			slog.Error("Faltan parametros para IO, se esperan [PC,nombreDispositivo, tiempo]") //TRANKI LUCHO, YO YA VERIFIQUÉ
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

		pc, err := strconv.Atoi(syscall.Params[0])
		if err != nil {
			slog.Error("PC inválido", "valor", syscall.Params[0])
			return
		}
		processes[syscall.PID-1].ProgramCounter = pc + 1 //Actualizo ProgramCounter
		rafaga, err := strconv.Atoi(syscall.Params[3])
		if err != nil {
			slog.Error("Ráfaga inválida", "valor", syscall.Params[3])
			return
		}
		if configKer.Scheduler_algorithm != "FIFO" {
			calcularEstimacionRafaga(processes[syscall.PID-1], rafaga)
		}
		processes[syscall.PID-1].CambiarEstado("BLOCKED")

		watcherSuspension(processes[syscall.PID-1])

		slog.Info(fmt.Sprintf("## %d - Bloqueado por IO: %s", syscall.PID, nombreDispositivo))
		//slog.Info("Encolado en cola de bloqueados del dispositvo "+nombreDispositivo, "PID", syscall.PID)
		//slog.Info("Datos del dispositivo ", "dispositivo", dispositivosIO[nombreDispositivo].Name, " estado", dispositivosIO[nombreDispositivo].State)
		if buscarCPUConPID(syscall.PID) != -1 {
			liberarCPU(buscarCPUConPID(syscall.PID))
		}
		if !colaReady.IsEmpty() {
			siguiente := colaReady.Dequeue()
			ejecutarProceso(siguiente.PID, siguiente.ProgramCounter)
		}
		inst := InstanciasDisponibles(nombreDispositivo)
		if inst != -1 {
			manejarIO(syscall.PID, nombreDispositivo, t, inst)
		} else {
			colaBloqueadosIO[nombreDispositivo].Enqueue(&IoReqFromCpu{PID: syscall.PID, time: t})
		}
	case "INIT_PROC":
		slog.Info("Syscall INIT_PROC recibida")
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
		if err != nil || tamanio < 0 {
			slog.Error("Tamanio invalido", "tamanio", syscall.Params[2])
			return
		}

		crearProcesoYEncolar(syscall.PID, nombreArchivo, tamanio)
		ejecutarProceso(syscall.PID-1, processes[syscall.PID-1].ProgramCounter)

	case "DUMP_MEMORY":
		pc, err := strconv.Atoi(syscall.Params[0])
		if err != nil {
			slog.Error("PC inválido", "valor", syscall.Params[0])
			return
		}
		processes[syscall.PID-1].ProgramCounter = pc + 1 //Actualizo ProgramCounter
		rafaga, err := strconv.Atoi(syscall.Params[1])
		if err != nil {
			slog.Error("Ráfaga inválida", "valor", syscall.Params[1])
			return
		}
		realizarDump(syscall.PID, rafaga)

	case "EXIT":
		pcb := processes[syscall.PID-1]
		if pcb.CurrentState == "EXIT" {
			slog.Debug("EXIT repetido ignorado", "PID", pcb.PID)
			return
		}
		finalizarProceso(processes[syscall.PID-1])

	case "YIELD":
		pc, err := strconv.Atoi(syscall.Params[0])
		if err != nil {
			slog.Error("PC inválido", "valor", syscall.Params[0])
			return
		}
		processes[syscall.PID-1].ProgramCounter = pc //Actualizo ProgramCounter
		rafaga, err := strconv.Atoi(syscall.Params[1])
		if err != nil {
			slog.Error("Ráfaga inválida", "valor", syscall.Params[1])
			return
		}
		calcularEstimacionRafaga(processes[syscall.PID-1], rafaga)
		pasarAready(processes[syscall.PID-1])
		if hayCpuLibre() {
			colaReady.Dequeue()
			ejecutarProceso(processes[syscall.PID-1].PID, processes[syscall.PID-1].ProgramCounter)
		}
	}
}

func handleSchedule(w http.ResponseWriter, r *http.Request) {
	slog.Info("Kernel: planificando procesos", "metodo", r.Method)
	w.Write([]byte("Kernel: planificando procesos..."))
}

func handleCPU(w http.ResponseWriter, r *http.Request) {
	var cpuData struct {
		ID     int    `json:"id"`
		IP     string `json:"ip"`
		Puerto int    `json:"puerto"`
	}

	if err := json.NewDecoder(r.Body).Decode(&cpuData); err != nil {
		slog.Error("Error al recibir handshake de CPU", "error", err)
		http.Error(w, "JSON inválido", http.StatusBadRequest)
		return
	}

	nuevaCPU := CPUInfo{
		ID:      cpuData.ID,
		IP:      cpuData.IP,
		Puerto:  cpuData.Puerto,
		Ocupada: false,
	}

	mutexCPUs.Lock()
	// CPUsDisponibles = append(CPUsDisponibles, nuevaCPU)
	CPUsDisponibles[nuevaCPU.ID] = &nuevaCPU

	mutexCPUs.Unlock()

	if !colaReady.IsEmpty() {
		siguiente := colaReady.Dequeue()
		ejecutarProceso(siguiente.PID, siguiente.ProgramCounter)
	}

	slog.Info("CPU registrada exitosamente", "ID", nuevaCPU.ID, "IP", nuevaCPU.IP, "Puerto", nuevaCPU.Puerto)
}

func ejecutarProceso(pid int, pc int) {
	mutexCPUs.Lock()
	defer mutexCPUs.Unlock()

	cpuLibre := buscarCpuLibre()
	if cpuLibre == nil {
		slog.Warn("No hay CPU libre en este momento", "PID", pid)
		return
	}

	prevPID := ProcesoXCpu[cpuLibre.ID] // 0 si nunca estuvo ocupada
	slog.Debug("Asignando CPU", "CPU", cpuLibre.ID, "PID actual", pid, "PID anterior", prevPID)

	ProcesoXCpu[cpuLibre.ID] = pid
	CPUsDisponibles[cpuLibre.ID].Ocupada = true

	url := fmt.Sprintf("http://%s:%d/dispatch", cpuLibre.IP, cpuLibre.Puerto)
	payload := map[string]int{"pid": pid, "pc": pc}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		slog.Error("Error serializando JSON para dispatch", "PID", pid, "error", err)
		finalizarProceso(processes[pid-1])
		CPUsDisponibles[cpuLibre.ID].Ocupada = false
		return
	}

	resp, err := http.Post(url, "application/json", bytes.NewBuffer(jsonData))
	if err != nil || resp.StatusCode != http.StatusOK {
		slog.Error("Error enviando a CPU", "PID", pid, "error", err)
		finalizarProceso(processes[pid-1])
		CPUsDisponibles[cpuLibre.ID].Ocupada = false
		return
	}

	processes[pid-1].CambiarEstado("EXEC")
	colaExec.Enqueue(processes[pid-1])
	processes[pid-1].InitialBurst = time.Now().UnixMilli()
	slog.Info("Enviado correctamente a CPU, con PC", "PID", pid, "CPU", cpuLibre.ID, "PC", pc)
}

// func buscarCpuLibre() *CPUInfo {
// 	var cpuLibre *CPUInfo
// 	for i := range CPUsDisponibles {
// 		if !CPUsDisponibles[i].Ocupada {
// 			cpuLibre = &CPUsDisponibles[i]
// 			return cpuLibre
// 		}
// 	}

// 	if cpuLibre == nil {
// 		slog.Warn("No hay CPUs disponibles en este momento")
// 	}
// 	return nil
// }

func buscarCpuLibre() *CPUInfo {
	for _, cpu := range CPUsDisponibles {
		if !cpu.Ocupada {
			return cpu
		}
	}

	slog.Warn("No hay CPUs disponibles en este momento")
	return nil
}

// func hayCpuLibre() bool {
// 	for i := range CPUsDisponibles {
// 		if !CPUsDisponibles[i].Ocupada {

// 			return true
// 		}
// 	}

// 	slog.Warn("No hay CPUs disponibles en este momento")
// 	return false
// }

func hayCpuLibre() bool {
	for _, cpu := range CPUsDisponibles {
		if !cpu.Ocupada {
			return true
		}
	}

	slog.Warn("No hay CPUs disponibles en este momento")
	return false
}

func realizarDump(pid int, rafaga int) {

	if configKer.Scheduler_algorithm != "FIFO" {
		calcularEstimacionRafaga(processes[pid-1], rafaga)
	}
	processes[pid-1].CambiarEstado("BLOCKED")
	colaBlocked.Enqueue(processes[pid-1])
	watcherSuspension(processes[pid-1])
	if buscarCPUConPID(pid) != -1 {
		liberarCPU(buscarCPUConPID(pid))
	}
	if !colaReady.IsEmpty() {
		siguiente := colaReady.Dequeue()
		ejecutarProceso(siguiente.PID, siguiente.ProgramCounter)
	}

	url := fmt.Sprintf("http://%s:%d/dump_memory?pid=%d", configKer.Ip_memory, configKer.Port_memory, pid)
	resp, err := http.Get(url)
	if err != nil || resp.StatusCode != http.StatusOK {
		slog.Error("Error al pedir DUMP_MEMORY", "PID", pid, "error", err)
		finalizarProceso(processes[pid-1])
		return
	}
	slog.Info("Dump de memoria generado correctamente")

	colaBlocked.Dequeue()

	if processes[pid-1].CurrentState == "BLOCKED" {
		pasarAready(processes[pid-1])
	} else {
		processes[pid-1].CambiarEstado("SUSPENDED_READY")
		colaSuspReady.Enqueue(processes[pid-1])
		intentarInicializarSiguiente()
	}

	if hayCpuLibre() {
		siguiente := colaReady.Dequeue()
		ejecutarProceso(siguiente.PID, siguiente.ProgramCounter)
	}
}

func consultarMemoria(pcb *PCB) bool {

	// ruta := "../utils/pseudocodigos/" + pcb.Filename
	// data, err := os.ReadFile(ruta)
	// if err != nil {
	// 	slog.Error("Error leyendo pseudocódigo", "err", err)
	// 	return false
	// }

	// instrucciones := strings.Split(strings.TrimSpace(string(data)), "\n")

	payload := struct {
		PID                 int    `json:"pid"`
		Nombre_pseudocodigo string `json:"nombre_pseudocodigo"`
		Tamano              int    `json:"tamano"`
	}{
		PID:                 pcb.PID,
		Nombre_pseudocodigo: pcb.Filename,
		Tamano:              pcb.MemorySize}

	b, err := json.Marshal(payload)
	if err != nil {
		slog.Error("Error al serializar PCB:", "error", err)
		return false
	}

	body := bytes.NewBuffer(b)
	slog.Info("## Realizamos handshake con Memoria")
	slog.Info("Payload", payload)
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

func finalizarProceso(pcb *PCB) {
	slog.Info(fmt.Sprintf("## %d - Finaliza el proceso", pcb.PID))
	// Mandamos a memoria que libere recursos
	data := map[string]int{"pid": pcb.PID}
	if buscarCPUConPID(pcb.PID) != -1 {
		liberarCPU(buscarCPUConPID(pcb.PID))
	}
	jsonData, _ := json.Marshal(data)
	url := fmt.Sprintf("http://%s:%d/finalizar?pid=%d", configKer.Ip_memory, configKer.Port_memory, pcb.PID)
	resp, err := http.Post(url, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		slog.Error("Error al finalizar proceso en Memoria", "error", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode <= 200 || resp.StatusCode >= 300 {
		pcb.CambiarEstado("EXIT")
		colaExit.Enqueue(pcb)
		pcb.LastBurst = float64(time.Now().UnixMilli() - pcb.InitialBurst)
		slog.Info("Proceso finalizado",
			"PID", pcb.PID,
			"Métricas de Estados", pcb.StateMetrics,
			"Tiempos por Estado (ms)", pcb.TimeMetrics)
	} else {
		slog.Warn("Memoria no respondió correctamente", "code", resp.StatusCode)
	}

	// Ahora sí: pasar otro proceso de NEW a READY
	intentarInicializarSiguiente()

	if !colaReady.IsEmpty() {
		siguiente := colaReady.Dequeue()
		ejecutarProceso(siguiente.PID, siguiente.ProgramCounter)
	}
	slog.Info("Terminé de finalizar el proceso", "PID", pcb.PID)
}

// Manejamos handshake de IO
func handleIO(w http.ResponseWriter, r *http.Request) {
	slog.Info("Kernel: Recibimos un handshake de IO")

	decoder := json.NewDecoder(r.Body)
	var data HandshakeReqFromIo
	err := decoder.Decode(&data)
	if err != nil {
		slog.Error("Kernel: Error al recibir el handshake de IO", "error", err)
		panic(err)
	}

	// Si todavia no tenemos dispositivo con este nombre

	dispositivosIO[data.Name] = append(dispositivosIO[data.Name], &DispositivoIO{
		Name:  data.Name,
		Ip:    data.Ip_io,
		Port:  data.Port_io,
		State: "DISPONIBLE",
		Pid:   0,
	})
	slog.Info("Kernel: Nuevo dispositivo de IO fue conectado exitosamente", "nombre", data.Name, "ip", data.Ip_io, "puerto", data.Port_io)

	if colaBloqueadosIO[data.Name] == nil {
		colaBloqueadosIO[data.Name] = NewIoqueue()
	}
	if !colaBloqueadosIO[data.Name].IsEmpty() {
		inst := InstanciasDisponibles(data.Name)
		if inst != -1 {
			siguiente := colaBloqueadosIO[data.Name].Dequeue()
			manejarIO(siguiente.PID, data.Name, siguiente.time, inst)
		}
	}

	w.WriteHeader(http.StatusOK)
}

func handleFinIO(w http.ResponseWriter, r *http.Request) {
	slog.Info("Recibimos fin de IO")

	decoder := json.NewDecoder(r.Body)
	var data HandshakeReqFromIo
	err := decoder.Decode(&data)
	if err != nil {
		slog.Error("Kernel: Error al recibir el handshake de IO", "error", err)
		panic(err)
	}
	inst := buscarInstanciaConPuerto(data.Port_io, data.Name)
	if inst != -1 {
		pid := dispositivosIO[data.Name][inst].Pid
		if pid != 0 {
			finalizarProceso(processes[pid-1])
		}
		dispositivosIO[data.Name] = append(dispositivosIO[data.Name][:inst], dispositivosIO[data.Name][inst+1:]...)
	}
}

// Ordenar READY por ráfaga para SJF
func ordenarReadyPorRafaga() {
	sort.Slice(colaReady.items, func(i, j int) bool {
		return colaReady.items[i].BurstEstimate < colaReady.items[j].BurstEstimate
	})
}

func ordenarReadyPorTamanio(cola *PCBQueue) {
	sort.Slice(cola.items, func(i, j int) bool {
		return float64(cola.items[i].MemorySize) < float64(cola.items[j].MemorySize)
	})
}

func verificarDesalojo(pcb *PCB) {
	if configKer.Scheduler_algorithm != "SRT" {
		return
	}
	if len(colaExec.items) == 0 {
		slog.Warn("verificarDesalojo: No hay procesos en EXEC para comparar")
		return
	}
	var mejorCPU int = -1
	var mejorPID int = -1
	var mayorBurst float64 = -1

	for cpuID, procIdx := range ProcesoXCpu {
		if procIdx >= 0 && procIdx < len(processes) {
			tiempoPasado := float64(time.Now().UnixMilli() - processes[procIdx].InitialBurst)
			burst := processes[procIdx].BurstEstimate - tiempoPasado
			if burst > mayorBurst {
				mayorBurst = burst
				mejorCPU = cpuID
				mejorPID = procIdx
			}
			slog.Debug("Comparando ráfagas para posible desalojo",
				"PID actual", processes[procIdx].PID,
				"Estimación restante", burst,
				"PID nuevo", pcb.PID,
				"Estimación nueva", pcb.BurstEstimate)
		} else {
			slog.Error("procIdx inválido en verificarDesalojo", "procIdx", procIdx)
		}
	}

	if mayorBurst > pcb.BurstEstimate {
		slog.Info("Proceso con menor ráfaga detectado. Desalojar", "PID nuevo", pcb.PID, "PID actual", mejorPID)
		enviarInterruptACPU(mejorCPU)
		if buscarCPUConPID(mejorCPU) != -1 {
			liberarCPU(buscarCPUConPID(mejorCPU))
		}
		// Aca deberías iniciar el proceso de desalojo
		// Por ejemplo: mandar /interrupt al CPU que tiene colaComparar
	}
}

func enviarInterruptACPU(mejorCPU int) error {
	cpu, ok := CPUsDisponibles[mejorCPU]
	if !ok {
		return fmt.Errorf("CPU con ID %d no encontrada", mejorCPU)
	}
	url := "http://" + cpu.IP + ":" +
		fmt.Sprintf("%d", cpu.Puerto) + "/interrupt"

	slog.Info("[Kernel] Enviando interrupción a CPU en ", "url", url)

	resp, err := http.Post(url, "application/json", bytes.NewBuffer([]byte{}))
	if err != nil {
		slog.Error("[Kernel] Error al enviar interrupción: ", "error", err)
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		slog.Error("[Kernel] La CPU respondió con error: ", "error", resp.Status)
		return fmt.Errorf("respuesta inválida: %s", resp.Status)
	}

	slog.Info("[Kernel] Interrupción enviada correctamente.")
	return nil
}

func buscarInstanciaConPuerto(puerto int, nombre string) int {
	instancias, existe := dispositivosIO[nombre]
	if !existe {
		return -1 // El dispositivo no existe
	}

	for i, instancia := range instancias {
		if instancia.Port == puerto {
			return i
		}
	}

	return -1 // No se encontró ninguna instancia con ese puerto
}

func buscarCPUConPID(pid int) int {
	for cpuID, pidActual := range ProcesoXCpu {
		if pidActual == pid {
			return cpuID
		}
	}
	return -1 // no se encontró
}

func liberarCPU(cpuid int) {
	cpu, ok := CPUsDisponibles[cpuid]
	if !ok {
		slog.Warn("Intento de liberar CPU inexistente", "cpuid", cpuid)
		return
	}
	if cpuid >= 0 {
		cpu.Ocupada = false
		ProcesoXCpu[cpuid] = 0
		slog.Info("CPU liberada", "cpu", cpuid)
	}
	//delete(ProcesoXCpu, cpuid)
}

func calcularEstimacionRafaga(pcb *PCB, momentoBloq int) {
	now := time.Now().UnixMilli()
	pcb.LastBurst = float64(now - pcb.InitialBurst)
	pcb.BurstEstimate = configKer.Alpha*pcb.LastBurst + (1-configKer.Alpha)*pcb.BurstEstimate
	slog.Info("Nueva estimación de ráfaga",
		"PID", pcb.PID,
		"Ráfaga real", pcb.LastBurst,
		"Resultado Estimación", pcb.BurstEstimate,
	)
}

func manejarRespuestaDeIo(pid int, nombreIO string, inst int, resp *http.Response) {
	dispositivosIO[nombreIO][inst].State = "DISPONIBLE"
	dispositivosIO[nombreIO][inst].Pid = 0
	slog.Info("Fin de IO", "PID", pid)
	//pasarAready(processes[pid-1])
	if processes[pid-1].CurrentState == "BLOCKED" {
		pasarAready(processes[pid-1])
	} else {
		processes[pid-1].CambiarEstado("SUSPENDED_READY")
		colaSuspReady.Enqueue(processes[pid-1])
		intentarInicializarSiguiente()
	}
	if hayCpuLibre() {
		colaReady.Dequeue()
		ejecutarProceso(processes[pid-1].PID, processes[pid-1].ProgramCounter)
	}

	if !colaBloqueadosIO[nombreIO].IsEmpty() {
		siguiente := colaBloqueadosIO[nombreIO].Dequeue()
		manejarIO(siguiente.PID, nombreIO, siguiente.time, inst)
	}
	resp.Body.Close()
}

func InstanciasDisponibles(nombre string) int {
	instancias, ok := dispositivosIO[nombre]
	if !ok {
		// No hay ningún dispositivo de ese tipo
		return -1
	}

	for i, instancia := range instancias {
		if instancia.State == "DISPONIBLE" {
			return i
		}
	}

	// Todas las instancias están ocupadas
	return -1
}

func pasarAready(proceso *PCB) {
	proceso.CambiarEstado("READY")
	colaReady.Enqueue(proceso)
	if configKer.Scheduler_algorithm != "FIFO" {
		slog.Info("Proceso en READY", "PID", proceso.PID, "BurstEstimate", proceso.BurstEstimate)
		ordenarReadyPorRafaga()
	}
	if configKer.Scheduler_algorithm == "SRT" {
		verificarDesalojo(proceso)
	}
}

func manejarIO(pid int, nombreIO string, tiempo int, inst int) {
	dispositivosIO[nombreIO][inst].State = "OCUPADO"
	dispositivosIO[nombreIO][inst].Pid = pid
	ip := dispositivosIO[nombreIO][inst].Ip
	puerto := dispositivosIO[nombreIO][inst].Port
	jsonReq, err := json.Marshal(map[string]interface{}{"time": tiempo, "pid": pid})
	if err != nil {
		slog.Error("Error al serializar JSON para IO", "PID", pid, "error", err)
		return
	}
	slog.Info("Previo mandar POST a IO")
	url := fmt.Sprintf("http://%s:%d/io", ip, puerto)
	resp, err := http.Post(url, "application/json; charset=utf-8", bytes.NewBuffer(jsonReq))
	if err != nil {
		slog.Error("Error al hacer POST to IO: ", "PID", pid, "error", err)
		return
	}
	slog.Info("Despues mandar POST a IO")
	defer manejarRespuestaDeIo(pid, nombreIO, inst, resp)
}

func watcherSuspension(pcb *PCB) {
	go func() {
		tiempoInicio := time.UnixMilli(pcb.LastStateChange)

		for {
			time.Sleep(100 * time.Millisecond)

			if pcb.CurrentState != "BLOCKED" {
				return
			}

			if time.Since(tiempoInicio) >= time.Millisecond*time.Duration(configKer.Suspension_time) {
				// Tiempo excedido: hay que suspender
				suspenderProceso(pcb) // lo pasa a SuspBlocked
				return
			}
		}
	}()
}

func desSuspenderProceso(pcb *PCB) bool {

	url := fmt.Sprintf("http://%s:%d/dessuspender?pid=%d", configKer.Ip_memory, configKer.Port_memory, pcb.PID)

	resp, err := http.Post(url, "application/json", nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		slog.Error("Error al dessuspender proceso en Memoria", "PID", pcb.PID)
		return false
	}

	colaSuspReady.EliminarPorID(pcb.PID)
	slog.Info("Proceso dessuspendido correctamente", "PID", pcb.PID)
	return true
}

func suspenderProceso(pcb *PCB) {

	/*data := map[string]int{"pid": pcb.PID}
	jsonData, _ := json.Marshal(data)
	url := fmt.Sprintf("http://%s:%d/suspender", configKer.Ip_memory, configKer.Port_memory)*/
	url := fmt.Sprintf("http://%s:%d/suspender?pid=%d", configKer.Ip_memory, configKer.Port_memory, pcb.PID)

	resp, err := http.Post(url, "application/json", nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		slog.Error("Error al suspender proceso en Memoria", "PID", pcb.PID)
		return
	}
	pcb.CambiarEstado("SUSPENDED_BLOCKED")
	colaSuspBlocked.Enqueue(pcb)
	slog.Info("Proceso suspendido correctamente", "PID", pcb.PID)
	intentarInicializarSiguiente()

}

// --------------------------------------------------------------------------
// MAIN
func main() {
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

	// Syscall INIT_PROC
	//http.HandleFunc("/createProcess", handleCreateProcess)

	http.HandleFunc("/syscall/", handleSyscall)

	http.HandleFunc("/crearCPU/", handleCPU)

	// Interno para debugging/testing
	http.HandleFunc("/schedule", handleSchedule)

	// Manejar handshake de IO
	http.HandleFunc("/handlePeticion", handleIO)
	http.HandleFunc("/FinIO", handleFinIO)

	//Leemos argumentos iniciales
	initialFilename := os.Args[1]
	initialSize, err := strconv.Atoi(os.Args[2])
	if err != nil {
		slog.Error("Tamaño inválido:", "tamanio", os.Args[2])
		return
	}

	CPUsDisponibles = make(map[int]*CPUInfo)

	dispositivosIO = map[string][]*DispositivoIO{}
	colaBloqueadosIO = make(map[string]*IoReqFromCpuQueue)

	// Iniciamos el servidor
	slog.Info("Iniciando servidor puerto", "Puerto", strconv.Itoa(configKer.Port_kernel))
	go func() {
		err = http.ListenAndServe(":"+strconv.Itoa(configKer.Port_kernel), nil)
		if err != nil {
			slog.Error("Error al iniciar el servidor de Kernel", "error", err)
		}
	}()
	//err = http.ListenAndServe(":"+strconv.Itoa(configKer.Port_kernel), nil)
	slog.Info("Servidor de Kernel iniciado", "puerto", strconv.Itoa(configKer.Port_kernel))

	fmt.Scanln()

	//Creación de Proceso Inicial
	initialPCB := createProcess(initialFilename, initialSize)
	slog.Info("Creando proceso inicial", "PCB Inicial", initialPCB)

	if consultarMemoria(initialPCB) {
		initialPCB.CambiarEstado("READY")
		colaReady.Enqueue(initialPCB)
		siguiente := colaReady.Dequeue()
		ejecutarProceso(siguiente.PID, siguiente.ProgramCounter)
		fmt.Scanln()
	}

}
