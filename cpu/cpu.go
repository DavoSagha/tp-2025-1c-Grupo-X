package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// --------------------------------------------------------------------------
// LOGGER
var Logger *slog.Logger
var interrumpir bool

func InitLogger(nombreArchivo string) {
	archivo, err := os.OpenFile(nombreArchivo, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0666)
	if err != nil {
		panic("No se pudo abrir el archivo de log: " + err.Error())
	}

	handler := slog.NewJSONHandler(archivo, nil) // o usar NewTextHandler si querés logs legibles
	Logger = slog.New(handler)
}

// --------------------------------------------------------------------------
// PROCESOS
type Proceso struct {
	PID       int `json:"pid"`
	PC        int `json:"pc"`
	TERMINADO bool
}
type InstruccionDecodificada struct {
	Tipo string
	Args []string
}
type DireccionLogica struct {
	Pagina uint32
	Offset uint32
}
type EntradaTLB struct {
	PID    int    // Proceso que hizo la traducción
	Pagina uint32 // Página lógica
	Marco  uint32 // ¡Este es el marco físico!
}
type TLB struct {
	Entradas    []EntradaTLB
	MaxEntradas int
}
type MMU struct {
	TLB       *TLB
	TamPagina uint32
}

var proceso = Proceso{
	PID: 0,
	PC:  0,
}

var mmu = new(MMU)

/*SYSCALL GENERAL*/
func hacerSyscall(endpoint string, payload any) error {
	data, _ := json.Marshal(payload)
	url := "http://127.0.0.1:8002/syscall/" + endpoint
	slog.Info("Enviando syscall", "URL", url)
	Logger.Info("Enviando syscall", "URL", url)
	resp, err := http.Post(url, "application/json", bytes.NewBuffer(data)) //Agregar Valores del Config
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("kernel respondió con error: %s", resp.Status)
	}
	return nil
}

/*MMU, TRADUCCIÓN DIR LOGICA/FISICA*/
func ParseDireccionLogica(dir uint32, tamPagina uint32) DireccionLogica {
	return DireccionLogica{
		Pagina: dir / tamPagina,
		Offset: dir % tamPagina,
	}
}
func (mmu *MMU) Traducir(pid int, dirLogica uint32) (dirFisica uint32, err error) {
	parsed := ParseDireccionLogica(dirLogica, mmu.TamPagina)

	// 1. Buscar en TLB
	if marco, ok := mmu.TLB.Buscar(pid, parsed.Pagina); ok {
		return marco*mmu.TamPagina + parsed.Offset, nil
	}

	// 2. Pedir a Memoria el marco para esa página
	marco, err := mmu.ConsultarPaginaEnMemoria(pid, parsed.Pagina)
	if err != nil {
		return 0, err // puede ser page fault
	}

	// 3. Guardar en TLB
	mmu.TLB.Agregar(pid, parsed.Pagina, marco)

	// 4. Calcular dirección física
	return marco*mmu.TamPagina + parsed.Offset, nil
}

/*FUNCIONES TLB*/
func (tlb *TLB) Buscar(pid int, pagina uint32) (uint32, bool) {
	for _, entrada := range tlb.Entradas {
		if entrada.PID == pid && entrada.Pagina == pagina {
			// ¡TLB hit!
			return entrada.Marco, true
		}
	}
	// TLB miss
	return 0, false
}
func (tlb *TLB) Agregar(pid int, pagina uint32, marco uint32) {
	// Buscar si ya existe
	for i, entrada := range tlb.Entradas {
		if entrada.PID == pid && entrada.Pagina == pagina {
			tlb.Entradas[i].Marco = marco
			return
		}
	}

	// Si no existe, agregar al final
	tlb.Entradas = append(tlb.Entradas, EntradaTLB{
		PID: pid, Pagina: pagina, Marco: marco,
	})
}

/*ConsultarPaginaEnMemoria*/
func (mmu *MMU) ConsultarPaginaEnMemoria(pid int, pagina uint32) (uint32, error) {
	resp, err := http.Get(fmt.Sprintf("http://%s:%d/obtener_marco?pid=%d&pagina=%d", configM.IPMemory, configM.PortMemory, pid, pagina))
	if err != nil {
		slog.Error("error al hacer GET a memoria: ", "error", err)
		Logger.Error("error al hacer GET a memoria: ", "error", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		slog.Error(fmt.Sprintf("memoria devolvió status: %d", resp.StatusCode))
		Logger.Error(fmt.Sprintf("memoria devolvió status: %d", resp.StatusCode))
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		slog.Error("Error leyendo cuerpo de respuesta", "error", err)
		Logger.Error("Error leyendo cuerpo de respuesta", "error", err)
	}

	var respuesta struct {
		Frame uint32 `json:"frame"`
	}

	err = json.Unmarshal(body, &respuesta)
	if err != nil {
		slog.Error("Error al parsear JSON de respuesta", "error", err)
		Logger.Error("Error al parsear JSON de respuesta", "error", err)
		return "", err
	}

	// if respuesta.Frame ==  {
	// 	slog.Error("Frame vacío obtenido de Memoria")
	// 	Logger.Error("Frame vacío obtenido de Memoria")
	// }

	if err := json.NewDecoder(resp.Body).Decode(&respuesta); err != nil {
		return 0, err
	}

	log.Printf("Obtener Marco: “PID: %d - OBTENER MARCO - Página: %d - Marco: %d", pid, pagina, respuesta.Frame)

	return respuesta.Frame, nil
}

func handleDispatch(w http.ResponseWriter, r *http.Request) {

	if err := json.NewDecoder(r.Body).Decode(&proceso); err != nil {
		slog.Error("Error al recibir proceso", "error", err)
		Logger.Error("Error al recibir proceso", "error", err)
		http.Error(w, "Error en formato de proceso", http.StatusBadRequest)
		return
	}
	slog.Info("Proceso recibido", "PID", proceso.PID, "PC", proceso.PC)
	Logger.Info("Proceso recibido", "PID", proceso.PID, "PC", proceso.PC)

	proceso.TERMINADO = false
	go cicloDeInstruccion()

	w.WriteHeader(http.StatusOK)
	w.Write([]byte("Proceso recibido OK"))

}
func cicloDeInstruccion() {
	slog.Info("Entrando al ciclo de instrucción", "PID", proceso.PID, "PC", proceso.PC)
	Logger.Info("Entrando al ciclo de instrucción", "PID", proceso.PID, "PC", proceso.PC)

	for {

		if interrumpir {
			timestamp := time.Now().UnixMilli() // tiempo en milisegundos

			Logger.Info("Proceso interrumpido", "PID", proceso.PID, "PC", proceso.PC, "timestamp", timestamp)
			slog.Info("Proceso interrumpido", "PID", proceso.PID, "PC", proceso.PC, "timestamp", timestamp)

			payload := map[string]interface{}{
				"pid": proceso.PID,
				"params": []string{
					fmt.Sprintf("%d", proceso.PC),
					fmt.Sprintf("%d", timestamp),
				},
			}

			err := hacerSyscall("YIELD", payload)
			if err != nil {
				Logger.Error("Error al enviar YIELD al Kernel", "error", err)
				slog.Error("Error al enviar YIELD al Kernel", "error", err)
			}

			interrumpir = false
			return
		}
		instruccion, err := fetch(proceso.PID, proceso.PC)
		if err != nil {
			Logger.Error("Fetch falló", "error", err)
			slog.Error("Fetch falló", "error", err)
			return
		}
		Logger.Info("Instrucción obtenida", "PC", proceso.PC, "instruccion", instruccion)
		slog.Info("Instrucción obtenida", "PC", proceso.PC, "instruccion", instruccion)

		instDecod, err := decode(instruccion)
		if err != nil {
			Logger.Error("Falló el decode de la instrucción", "error", err)
			slog.Error("Falló el decode de la instrucción", "error", err)
			return
		}

		proceso.TERMINADO = false

		execute(instDecod, &proceso, mmu)

		if proceso.TERMINADO {
			Logger.Info("Proceso terminado localmente", "PID", proceso.PID)
			slog.Info("Proceso terminado localmente", "PID", proceso.PID)
			return
		}
	}
}
func handleInterrupt(w http.ResponseWriter, r *http.Request) {

	Logger.Info("Se recibió una señal de interrupción desde el Kernel")
	slog.Info("Se recibió una señal de interrupción desde el Kernel")
	log.Printf("## Llega interrupción al puerto Interrupt")

	interrumpir = true

	w.WriteHeader(http.StatusOK)
	w.Write([]byte("CPU: Interrupción marcada para próxima instrucción"))
}

/*FUNCIONES CICLO DE INSTRUCCIÓN*/
func fetch(pid int, pc int) (string, error) {
	resp, err := http.Get(fmt.Sprintf("http://localhost:8001/instruccion?pid=%d&indice=%d", pid, pc))
	if err != nil {
		slog.Error("error al hacer GET a memoria: ", "error", err)
		Logger.Error("error al hacer GET a memoria: ", "error", err)
		return "", fmt.Errorf("error al hacer GET a memoria: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		slog.Error(fmt.Sprintf("memoria devolvió status: %d", resp.StatusCode))
		Logger.Error(fmt.Sprintf("memoria devolvió status: %d", resp.StatusCode))
		return "", fmt.Errorf("memoria devolvió status: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		slog.Error("Error leyendo cuerpo de respuesta", "error", err)
		Logger.Error("Error leyendo cuerpo de respuesta", "error", err)
		return "", fmt.Errorf("error leyendo cuerpo de respuesta: %w", err)
	}

	var instruccionJSON struct {
		Instruccion string `json:"instruccion"`
	}

	err = json.Unmarshal(body, &instruccionJSON)
	if err != nil {
		slog.Error("Error al parsear JSON de instrucción", "error", err)
		Logger.Error("Error al parsear JSON de instrucción", "error", err)
		return "", err
	}

	if instruccionJSON.Instruccion == "" {
		slog.Error("Instrucción vacía obtenida de Memoria")
		Logger.Error("Instrucción vacía obtenida de Memoria")
		return "", fmt.Errorf("instrucción vacía")
	}

	log.Printf("## PID: %d - FETCH - Program Counter: %d", pid, pc)
	return instruccionJSON.Instruccion, nil
}
func decode(instruccion string) (*InstruccionDecodificada, error) {
	partes := strings.Fields(instruccion)
	if len(partes) == 0 {
		slog.Error("instrucción vacía", "error", errors.New("instrucción vacía"))

		Logger.Error("instrucción vacía", "error", errors.New("instrucción vacía"))
		return nil, errors.New("instrucción vacía")
	}

	Logger.Info("Instrucción decodificada con éxito")
	return &InstruccionDecodificada{
		Tipo: partes[0],
		Args: partes[1:],
	}, nil
}

func execute(inst *InstruccionDecodificada, pcb *Proceso, mmu *MMU) {

	log.Printf("## PID: %d - Ejecutando: %s - %s", pcb.PID, inst.Tipo, inst.Args[1])

	switch inst.Tipo {
	case "NOOP":
		slog.Info(fmt.Sprintf("Ejecutando instrucción NOOP para PID %d", pcb.PID))
		Logger.Info(fmt.Sprintf("Ejecutando instrucción NOOP para PID %d", pcb.PID))

		// Esperamos un ciclo. Idealmente parametrizado, acá lo hacemos simbólicamente:
		time.Sleep(time.Millisecond * time.Duration(configM.CicloCpuMs)) // simulamos 1 ciclo = 100ms (configurable)

		// Avanzamos al siguiente paso en el código del proceso
		pcb.PC++

	case "WRITE":
		url := fmt.Sprintf("http://%s:%d/escribir_memoria_usuario/", configM.IPMemory, configM.PortMemory)

		if len(inst.Args) < 2 {
			Logger.Error("WRITE mal formada")
			slog.Error("WRITE mal formada")
			return
		}

		// Parseo de la dirección lógica
		dirLogica, err := strconv.ParseUint(inst.Args[0], 10, 32)
		if err != nil {
			Logger.Error("WRITE: dirección inválida")
			slog.Error("WRITE: dirección inválida")
			return
		}

		dato := inst.Args[1]

		// Traducción a dirección física
		dirFisica, err := mmu.Traducir(pcb.PID, uint32(dirLogica))
		if err != nil {
			Logger.Error(fmt.Sprintf("Fallo en traducción de WRITE: %v", err))
			slog.Error(fmt.Sprintf("Fallo en traducción de WRITE: %v", err))
			return
		}

		slog.Info(fmt.Sprintf("PID %d escribe '%s' en dirección física %d", pcb.PID, dato, dirFisica))
		Logger.Info(fmt.Sprintf("PID %d escribe '%s' en dirección física %d", pcb.PID, dato, dirFisica))
		log.Printf("PID: %d - Acción: ESCRIBIR - Dirección Física: %d - Valor: %s", pcb.PID, dirFisica, dato)

		data := map[string]interface{}{
			"direccion": dirFisica,
			"dato":      dato,
		}

		jsonData, _ := json.Marshal(data)
		resp, err := http.Post(url, "application/json", bytes.NewBuffer(jsonData)) //Agregar Valores del Config
		if err != nil {
			Logger.Error(fmt.Sprintf("Fallo en traducción de WRITE: %v", err))
			slog.Error(fmt.Sprintf("Fallo en traducción de WRITE: %v", err))
			return
		}
		defer resp.Body.Close()

		pcb.PC++

	case "READ":
		if len(inst.Args) < 2 {
			Logger.Error("READ mal formada")
			slog.Error("READ mal formada")
			return
		}
		dirLogica, err := strconv.ParseUint(inst.Args[0], 10, 32)
		if err != nil {
			slog.Error("READ: dirección inválida")
			Logger.Error("READ: dirección inválida")
			return
		}
		tamanio, _ := strconv.ParseUint(inst.Args[1], 10, 32)
		dirFisica, err := mmu.Traducir(pcb.PID, uint32(dirLogica))
		if err != nil {
			Logger.Error("Fallo en traducción de READ: %v", err)
			slog.Error("Fallo en traducción de READ: %v", err)
			return
		}
		slog.Info(fmt.Sprintf("PID %d realiza READ de %d bytes desde dirección física %d", pcb.PID, tamanio, dirFisica))
		Logger.Info(fmt.Sprintf("PID %d realiza READ de %d bytes desde dirección física %d", pcb.PID, tamanio, dirFisica))

		pcb.PC++

		resp, err := http.Get(fmt.Sprintf("http://localhost:8001/leer_memoria_usuario?direccion=%d", dirFisica))
		if err != nil {
			slog.Error("error al hacer GET a memoria: ", "error", err)
			Logger.Error("error al hacer GET a memoria: ", "error", err)
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			slog.Error(fmt.Sprintf("memoria devolvió status: %d", resp.StatusCode))
			Logger.Error(fmt.Sprintf("memoria devolvió status: %d", resp.StatusCode))
			return
		}

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			slog.Error("Error leyendo cuerpo de respuesta", "error", err)
			Logger.Error("Error leyendo cuerpo de respuesta", "error", err)
			return
		}

		bodyStr := string(body)
		fmt.Println("Respuesta:", bodyStr)
		Logger.Info("Datos leídos por PID %d: %v", pcb.PID, bodyStr)
		log.Printf("PID: %d - Acción: LEER - Dirección Física: %d - Valor: %s", pcb.PID, dirFisica, bodyStr)

	case "GOTO":
		if len(inst.Args) < 1 {
			Logger.Error("GOTO mal formado")
			slog.Error("GOTO mal formado")
			return
		}

		nuevoPC, err := strconv.Atoi(inst.Args[0])
		if err != nil {
			slog.Error("GOTO: valor de PC inválido")
			Logger.Error("GOTO: valor de PC inválido")
			return
		}

		Logger.Info("Salta a la instrucción ", "PID", pcb.PID, "PC", nuevoPC)
		pcb.PC = nuevoPC

	case "IO":
		if len(inst.Args) < 2 {
			Logger.Error("IO mal formada, se espera nombre y tiempo.")
			slog.Error("IO mal formada, se espera nombre y tiempo.")
			return
		}

		dispositivo := inst.Args[0]
		duracion, err := strconv.Atoi(inst.Args[1])
		if err != nil {
			Logger.Error("IO: duración inválida")
			slog.Error("IO: duración inválida")
			return
		}

		Logger.Info("Solicita operación de IO por ", "PID", pcb.PID, "dispositivo", dispositivo, "duracion", duracion)
		slog.Info("Solicita operación de IO por ", "PID", pcb.PID, "dispositivo", dispositivo, "duracion", duracion)

		timestamp := time.Now().UnixMilli() // tiempo en milisegundos
		payload := map[string]interface{}{
			"pid": pcb.PID,
			"params": []string{
				fmt.Sprintf("%d", pcb.PC),
				dispositivo,
				fmt.Sprintf("%d", duracion),
				fmt.Sprintf("%d", timestamp),
			},
		}

		err = hacerSyscall("IO", payload)
		if err != nil {
			Logger.Error("Fallo en syscall IO: ", "error", err)
			slog.Error("Fallo en syscall IO: ", "error", err)
			return
		}
		proceso.TERMINADO = true
		// ❗ No se avanza el PC: el proceso se bloquea

		return

	case "INIT_PROC":
		if len(inst.Args) < 2 {
			Logger.Error("INIT_PROC mal formada")
			slog.Error("INIT_PROC mal formada")
			return
		}

		archivo := inst.Args[0]
		tamanio, err := strconv.Atoi(inst.Args[1])
		if err != nil {
			Logger.Error("Error al parsear tamaño en INIT_PROC: ", "error", err)
			slog.Error("Error al parsear tamaño en INIT_PROC: ", "error", err)
			return
		}

		Logger.Info("Solicita INIT_PROC: ", "PID", pcb.PID, "archivo", archivo, "tamanio", tamanio)
		slog.Info("Solicita INIT_PROC: ", "PID", pcb.PID, "archivo", archivo, "tamanio", tamanio)

		payload := map[string]interface{}{
			"pid": pcb.PID,
			"params": []string{
				fmt.Sprintf("%d", pcb.PC),
				archivo,
				fmt.Sprintf("%d", tamanio),
			},
		}

		err = hacerSyscall("INIT_PROC", payload)
		if err != nil {
			Logger.Error("Error al enviar INIT_PROC al Kernel", "Error", err)
			slog.Error("Error al enviar INIT_PROC al Kernel", "Error", err)
			return
		} else {
			slog.Info("INIT_PROC syscall enviada correctamente")
			Logger.Info("INIT_PROC syscall enviada correctamente")
		}

		pcb.PC++

	case "DUMP_MEMORY":
		Logger.Info("Ejecuta DUMP_MEMORY", "PID", pcb.PID)
		timestamp := time.Now().UnixMilli() // tiempo en milisegundos
		payload := map[string]interface{}{
			"pid": pcb.PID,
			"params": []string{
				fmt.Sprintf("%d", pcb.PC),
				fmt.Sprintf("%d", timestamp),
			},
		}

		err := hacerSyscall("DUMP_MEMORY", payload)
		if err != nil {
			slog.Error(fmt.Sprintf("Error al enviar DUMP_MEMORY al Kernel: %v", err))
			Logger.Error(fmt.Sprintf("Error al enviar DUMP_MEMORY al Kernel: %v", err))
			return
		}

		pcb.PC++

	case "EXIT":
		Logger.Info(fmt.Sprintf("PID %d ejecuta EXIT", pcb.PID))
		slog.Info(fmt.Sprintf("PID %d ejecuta EXIT", pcb.PID))

		payload := map[string]interface{}{
			"pid":    pcb.PID,
			"params": []string{},
		}

		err := hacerSyscall("EXIT", payload)
		if err != nil {
			Logger.Error(fmt.Sprintf("Error al enviar EXIT al Kernel: %v", err))
			slog.Error(fmt.Sprintf("Error al enviar EXIT al Kernel: %v", err))

			return
		}

		// No incrementamos el PC porque el proceso termina
		Logger.Info("PID %d finalizado correctamente", pcb.PID)
		slog.Info("PID %d finalizado correctamente", pcb.PID)

		proceso.TERMINADO = true
		return // salís del ciclo de ejecución (si estás en un loop)

	default:
		Logger.Error("Instrucción desconocida", "error", errors.New("Instrucción desconocida"))
		slog.Error("Instrucción desconocida", "error", errors.New("Instrucción desconocida"))
	}
}

// --------------------------------------------------------------------------
// CONFIG
var configM Config

type Config struct {
	//PortCPU          int    `json:"port_cpu"` (Usualmente el 8000)
	IPCPU            string `json:"ip_cpu"`
	IPMemory         string `json:"ip_memory"`
	PortMemory       int    `json:"port_memory"`
	IPKernel         string `json:"ip_kernel"`
	PortKernel       int    `json:"port_kernel"`
	TLBEntries       int    `json:"tlb_entries"`
	TLBReplacement   string `json:"tlb_replacement"`
	CacheEntries     int    `json:"cache_entries"`
	CacheReplacement string `json:"cache_replacement"`
	CacheDelay       int    `json:"cache_delay"`
	LogLevel         string `json:"log_level"`
	CicloCpuMs       int    `json:"ciclo_cpu_ms"`
}

func cargarConfig(path string) (Config, error) {
	var configL Config

	file, err := os.ReadFile(path)

	if err != nil {
		return configL, err
	}

	err = json.Unmarshal(file, &configL)
	if err != nil {
		return configL, err
	}

	return configL, nil
}

// --------------------------------------------------------------------------
// MAIN
func main() {

	/*CREAR ARCHIVO DE LOGS*/
	InitLogger("cpu.log")

	//configM, errC := cargarConfig("config.json")
	//if errC != nil {
	//	Logger.Error("El archivo de configuración no fue cargado correctamente.")
	//}

	http.HandleFunc("/dispatch", handleDispatch)   //localhost:123.99.900:8080/dispatch
	http.HandleFunc("/interrupt", handleInterrupt) //localhost:123.99.900:8080/interrupt
	id := flag.Int("id", 0, "ID de la CPU")
	puerto := flag.Int("puerto", 0, "Puerto donde escucha esta CPU")
	flag.Parse()

	if *puerto == 0 || *id == 0 {
		slog.Error("Faltan argumentos obligatorios", "id", *id, "puerto", *puerto)
		os.Exit(1)
	}

	config, err := cargarConfig("config.json")
	if err != nil {
		slog.Error("El archivo de configuración no fue cargado correctamente.")
	}

	cpuData := map[string]interface{}{
		"id":     *id,
		"ip":     config.IPCPU,
		"puerto": *puerto,
	}

	jsonData, _ := json.Marshal(cpuData)
	url := fmt.Sprintf("http://%s:%d/crearCPU/", config.IPKernel, config.PortKernel)

	resp, err := http.Post(url, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		slog.Error("Error al enviar handshake de CPU al Kernel", "error", err)
		return
	}
	defer resp.Body.Close()
	slog.Info("Handshake de CPU enviado al Kernel", "respuesta", resp.Status)

	slog.Info("Servidor de CPU iniciado", "puerto", puerto)
	addr := fmt.Sprintf(":%d", *puerto)
	err = http.ListenAndServe(addr, nil)
	if err != nil {
		Logger.Error("Error al iniciar el servidor de CPU", "error", err)
		slog.Error("Error al iniciar el servidor de CPU", "error", err)
	}
}
