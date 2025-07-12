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
	PID       int    // Proceso que hizo la traducción
	Pagina    uint32 // Página lógica
	Marco     uint32 // ¡Este es el marco físico!
	UltimoUso time.Time
}
type TLB struct {
	Entradas    []EntradaTLB
	MaxEntradas int
	Reemplazo   string //algoritmo reemplazo FIFO o LRU
}

type MMU struct {
	TLB       *TLB
	TamPagina uint32
}

type EntradaCache struct {
	PID        int    // De qué proceso es
	Pagina     uint32 // Página lógica
	Contenido  []byte // Los datos reales (la página en sí)
	Modificado bool   // Dirty bit
	Uso        bool   // Bit de uso para CLOCK
}

type CachePaginas struct {
	Entradas     []EntradaCache
	MaxEntradas  int
	Reemplazo    string // "CLOCK" o "CLOCK-M"
	punteroClock int    // para implementar el algoritmo CLOCK
	Delay        time.Duration
}

var proceso = Proceso{
	PID: 0,
	PC:  0,
}

var mmu *MMU
var configM Config
var cache *CachePaginas

/*SYSCALL GENERAL*/
func hacerSyscall(endpoint string, payload any) error {
	data, _ := json.Marshal(payload)
	url := fmt.Sprintf("http://%s:%d/syscall/%s", configM.IPKernel, configM.PortKernel, endpoint)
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

// devuelve direccion fisica
// funcion padre, hijos (buscar, agregar, consultarPaginaEnMemoria)
func (mmu *MMU) Traducir(pid int, dirLogica uint32) (dirFisica uint32, err error) {
	parsed := ParseDireccionLogica(dirLogica, mmu.TamPagina)

	// 1. Buscar en TLB
	if marco, ok := mmu.TLB.Buscar(pid, parsed.Pagina); ok {
		Logger.Info("PID:", pid, "- TLB Hit - Página:", parsed.Pagina)
		return marco*mmu.TamPagina + parsed.Offset, nil
	}

	// 2. Pedir a Memoria el marco para esa página
	marco, err := mmu.ConsultarPaginaEnMemoria(pid, parsed.Pagina)
	Logger.Info("PID:", pid, "- TLB MISS - Página:", parsed.Pagina)
	if err != nil {
		return 0, err // puede ser page fault
	}

	Logger.Info("PID: %d - OBTENER MARCO - Página: %d - Marco: %d", pid, parsed.Pagina, marco)
	// 3. Guardar en TLB
	if configM.TLBEntries > 0 {
		mmu.TLB.Agregar(pid, parsed.Pagina, marco)
	}

	// 4. Calcular dirección física
	return marco*mmu.TamPagina + parsed.Offset, nil
}

/*FUNCIONES TLB*/
func (tlb *TLB) Buscar(pid int, pagina uint32) (uint32, bool) {
	for _, entrada := range tlb.Entradas {
		if entrada.PID == pid && entrada.Pagina == pagina {
			if tlb.Reemplazo == "LRU" {
				entrada.UltimoUso = time.Now()
			}
			// ¡TLB hit!
			return entrada.Marco, true
		}
	}
	// TLB miss, y retorno FALSE
	return 0, false
}
func (tlb *TLB) Agregar(pid int, pagina uint32, marco uint32) {
	//creo la nueva entrada
	nuevo := EntradaTLB{
		PID:       pid,
		Pagina:    pagina,
		Marco:     marco,
		UltimoUso: time.Now(),
	}
	// Si ya existe, actualizar
	for i, entrada := range tlb.Entradas {
		if entrada.PID == pid && entrada.Pagina == pagina {
			tlb.Entradas[i].Marco = marco
			if tlb.Reemplazo == "LRU" {
				tlb.Entradas[i].UltimoUso = time.Now()
			}
			return
		}
	}

	//si tengo espacio en la tlb, la agrego sin problemas
	if len(tlb.Entradas) < tlb.MaxEntradas {
		tlb.Entradas = append(tlb.Entradas, nuevo)
	} else {
		switch tlb.Reemplazo {
		case "FIFO":
			tlb.Entradas = tlb.Entradas[1:]
			tlb.Entradas = append(tlb.Entradas, nuevo)
		case "LRU":
			indiceVictima := 0
			menorUso := tlb.Entradas[0].UltimoUso
			for i, entrada := range tlb.Entradas {
				if entrada.UltimoUso.Before(menorUso) {
					menorUso = entrada.UltimoUso
					indiceVictima = i
				}
			}
			tlb.Entradas = append(tlb.Entradas[:indiceVictima], append([]EntradaTLB{nuevo}, tlb.Entradas[indiceVictima+1:]...)...)
		}
	}
}

/*ConsultarPaginaEnMemoria*/
// consultamos en la tabla de paginas, en qué marco se enmcuentra la pagina que busco.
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
		return 0, err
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

// devuelve el contenido de la posición de memoria que le pasé(dir fisica)
// lo utiliza Read
// @@
func (mmu *MMU) LeerDeMemoria(dirFisica uint32) (byte, error) {
	url := fmt.Sprintf("http://%s:%d/leer_memoria_usuario?direccion=%d", configM.IPMemory, configM.PortMemory, dirFisica)
	resp, err := http.Get(url)
	if err != nil {
		return 0, fmt.Errorf("error al hacer GET a Memoria: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("Memoria respondió con error: %s", resp.Status)
	}

	var res struct {
		Valor byte `json:"valor"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return 0, fmt.Errorf("fallo al decodificar respuesta de Memoria: %w", err)
	}

	return res.Valor, nil
}

/*---------------------------------*/
/*FUNCIONES CACHE*/
//funcion que simula delay
func (cache *CachePaginas) SimularAcceso() {
	if cache.Delay > 0 {
		time.Sleep(cache.Delay)
	}
}

// devuelve el contenido de la pagina que busco
// si no está, la agrega, con el pid y pagina que le pasé(su contenido se agrega con mmu.PedirContenidoPagina)
func (cache *CachePaginas) ObtenerPagina(pid int, pagina uint32, mmu *MMU) ([]byte, error) {
	//var entrada EntradaCache
	cache.SimularAcceso()
	// 1. Buscar en caché
	for i := range cache.Entradas {
		entrada := &cache.Entradas[i]
		if entrada.PID == pid && entrada.Pagina == pagina {
			entrada.Uso = true
			Logger.Info("PID: %d - Cache Hit - Página: %d", pid, pagina)
			return entrada.Contenido, nil
		}
	}

	Logger.Info("PID: %d - Cache Miss - Página: %d", pid, pagina)

	// 2. Pedir página a Memoria
	contenido, err := mmu.PedirContenidoPagina(pid, pagina)
	if err != nil {
		return nil, fmt.Errorf("fallo al pedir contenido a Memoria: %v", err)
	}

	// 3. Si hay espacio, agregamos directamente
	if len(cache.Entradas) < cache.MaxEntradas {
		nueva := EntradaCache{
			PID:       pid,
			Pagina:    pagina,
			Contenido: contenido,
			Uso:       true,
		}
		Logger.Info("PID: %d - Cache Add - Página: %d", pid, pagina)
		cache.Entradas = append(cache.Entradas, nueva)
		return nueva.Contenido, nil
	}

	// 4. Si está llena, usar CLOCK para reemplazar una entrada de mi caché
	if cache.MaxEntradas != 0 {

		switch cache.Reemplazo {
		case "CLOCK":
			for {
				entrada := &cache.Entradas[cache.punteroClock]
				if !entrada.Uso {
					*entrada = EntradaCache{
						PID:       pid,
						Pagina:    pagina,
						Contenido: contenido,
						Uso:       true,
					}
					return entrada.Contenido, nil
				} else {
					entrada.Uso = false
				}
				cache.punteroClock = (cache.punteroClock + 1) % cache.MaxEntradas
			}

		case "CLOCK-M":

			for {
				// Primera pasada: Uso = false, Modificado = false
				for i := 0; i < cache.MaxEntradas; i++ {
					entrada := &cache.Entradas[cache.punteroClock]
					if !entrada.Uso && !entrada.Modificado {
						*entrada = EntradaCache{
							PID:       pid,
							Pagina:    pagina,
							Contenido: contenido,
							Uso:       true,
						}
						cache.punteroClock = (cache.punteroClock + 1) % cache.MaxEntradas
						Logger.Info("CACHE: Victima encontrada- Entrada modificada - Reemplazo página exitoso - PID: %d Página: %d", entrada.PID, entrada.Pagina)
						return entrada.Contenido, nil
					}
					cache.punteroClock = (cache.punteroClock + 1) % cache.MaxEntradas
				}

				// Segunda pasada: Uso = false, Modificado = true
				for i := 0; i < cache.MaxEntradas; i++ {
					entrada := &cache.Entradas[cache.punteroClock]
					if !entrada.Uso && entrada.Modificado {
						Logger.Info("CACHE: Victima encontrada , escribiendo en Memoria - PID: %d Página: %d", entrada.PID, entrada.Pagina)
						dirFisica, err := mmu.Traducir(entrada.PID, entrada.Pagina*uint32(mmu.TamPagina))
						if err == nil {
							//POST
							mmu.EscribirEnMemoria(dirFisica, entrada.Contenido)
						}

						*entrada = EntradaCache{
							PID:       pid,
							Pagina:    pagina,
							Contenido: contenido,
							Uso:       true,
						}

						frame := dirFisica / mmu.TamPagina //no hay offset, dirFisica es multiplo de tamPagina
						Logger.Info("PID: %d - Memory Update - Página: %d - Frame: %d", entrada.PID, entrada.Pagina, frame)
						cache.punteroClock = (cache.punteroClock + 1) % cache.MaxEntradas
						return entrada.Contenido, nil
					}

					entrada.Uso = false
					cache.punteroClock = (cache.punteroClock + 1) % cache.MaxEntradas
				}
			}

		}
	}
	return contenido, nil
}

// Si la cache está llena, mandamos el dato modificado de la entrada a eliminar a memoria. Funcion hijo de obtenerPagina
func (mmu *MMU) EscribirEnMemoria(dirFisica uint32, contenido []byte) error {
	payload := map[string]interface{}{
		"direccion_fisica": dirFisica,
		"contenido":        contenido,
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("fallo serializando payload: %w", err)
	}

	url := fmt.Sprintf("http://%s:%d/escribir_memoria_usuario", configM.IPMemory, configM.PortMemory)
	resp, err := http.Post(url, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		Logger.Info("fallo al hacer POST a Memoria: %w", err)
		return fmt.Errorf("fallo al hacer POST a Memoria: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		Logger.Info("Memoria respondió con error: %s", resp.Status)
		return fmt.Errorf("Memoria respondió con error: %s", resp.Status)
	}

	Logger.Info("Escribimos en memoria con éxito: %s", err)
	return nil
}

//Pedir contenido a memoria si no esá en caché

// le pido a memoria el contenido de la pagina que quiero
// funcion padre (hijo:traducir)
func (mmu *MMU) PedirContenidoPagina(pid int, pagina uint32) ([]byte, error) {
	dirLogica := pagina * mmu.TamPagina

	// 1. Traducir a dirección física
	dirFisica, err := mmu.Traducir(pid, dirLogica)
	if err != nil {
		return nil, fmt.Errorf("falló traducción de dirección lógica: %v", err)
	}

	// 2. Pedir contenido a Memoria
	url := fmt.Sprintf("http://%s:%d/escribir_memoria_usuario/", configM.IPMemory, configM.PortMemory)
	body := map[string]any{
		"direccion_fisica": dirFisica,
		"tamano":           mmu.TamPagina,
	}

	//convertivo el json a array de bytes
	jsonData, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("error armando JSON: %v", err)
	}

	//POST, esto es síncronico, espero la respuesta
	//bytes.NewBuffer convierte el array en buffer de lectura/escritura
	resp, err := http.Post(url, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("fallo conexión con Memoria: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("error de Memoria: %s", resp.Status)
	}

	//tranformamos la respuesta(de buffer) en array de bytes
	contenido, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("fallo al leer contenido: %v", err)
	}

	return contenido, nil
}

/*ENDPOINTS*/
func handleDispatch(w http.ResponseWriter, r *http.Request) {

	//con .Decode le asigno a proceso los valores actuales a ejectuar, PID e Instruccion.
	if err := json.NewDecoder(r.Body).Decode(&proceso); err != nil {
		slog.Error("Error al recibir proceso", "error", err)
		Logger.Error("Error al recibir proceso", "error", err)
		http.Error(w, "Error en formato de proceso", http.StatusBadRequest)
		return
	}
	slog.Info("Proceso recibido", "PID", proceso.PID, "PC", proceso.PC)
	Logger.Info("Proceso recibido", "PID", proceso.PID, "PC", proceso.PC)

	interrumpir = false
	proceso.TERMINADO = false
	go cicloDeInstruccion()

	w.WriteHeader(http.StatusOK)
	w.Write([]byte("Proceso recibido OK"))

}

// preguntar para que sirve YIELD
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
		// Logger.Info("Solicitud de instrucción", "PID", proceso.PID, "PC", proceso.PC)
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

	Logger.Info("## Llega interrupción al puerto Interrupt")
	slog.Info("Se recibió una señal de interrupción desde el Kernel")
	log.Printf("## Llega interrupción al puerto Interrupt")

	interrumpir = true

	w.WriteHeader(http.StatusOK)
	w.Write([]byte("CPU: Interrupción marcada para próxima instrucción"))
}

/*FIN ENDPOINTS*/

/*FUNCIONES CICLO DE INSTRUCCIÓN*/
func fetch(pid int, pc int) (string, error) {
	Logger.Info("## PID: %d - FETCH - Program Counter: %d", pid, pc)
	url := fmt.Sprintf("http://%s:%d/instruccion?pid=%d&indice=%d", configM.IPMemory, configM.PortMemory, pid, pc)
	resp, err := http.Get(url) // esto se envia a memoria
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
	Logger.Info("## PID: %d - Ejecutando: %s - %v", pcb.PID, inst.Tipo, inst.Args)
	if len(inst.Args) == 0 {
		log.Printf("## PID: %d - Ejecutando: %s", pcb.PID, inst.Tipo)
	}

	if len(inst.Args) == 1 {
		log.Printf("## PID: %d - Ejecutando: %s - %s", pcb.PID, inst.Tipo, inst.Args[0])
	}

	if len(inst.Args) == 2 {
		log.Printf("## PID: %d - Ejecutando: %s - %s - %s", pcb.PID, inst.Tipo, inst.Args[0], inst.Args[1])
	}

	switch inst.Tipo {
	case "NOOP":
		slog.Info(fmt.Sprintf("Ejecutando instrucción NOOP para PID %d", pcb.PID))
		Logger.Info(fmt.Sprintf("Ejecutando instrucción NOOP para PID %d", pcb.PID))

		// Esperamos un ciclo. Idealmente parametrizado, acá lo hacemos simbólicamente:
		time.Sleep(time.Millisecond * time.Duration(configM.CicloCpuMs)) // simulamos 1 ciclo = 100ms (configurable)

		// Avanzamos al siguiente paso en el código del proceso
		pcb.PC++

	case "WRITE":

		if len(inst.Args) < 2 {
			Logger.Error("WRITE mal formada")
			slog.Error("WRITE mal formada")
			return
		}

		// Parseo dirección lógica
		dirLogica, err := strconv.ParseUint(inst.Args[0], 10, 32)
		if err != nil {
			Logger.Error("WRITE: dirección inválida")
			slog.Error("WRITE: dirección inválida")
			return
		}

		dato := inst.Args[1]
		dirLogicaUint := uint32(dirLogica)

		// Traducción a dirección física
		dirFisica, err := mmu.Traducir(pcb.PID, dirLogicaUint)
		if err != nil {
			Logger.Error(fmt.Sprintf("Fallo en traducción de WRITE: %v", err))
			slog.Error(fmt.Sprintf("Fallo en traducción de WRITE: %v", err))
			return
		}

		// Determinar página y offset
		tamPagina := mmu.TamPagina
		pagina := dirLogicaUint / uint32(tamPagina)
		offset := dirLogicaUint % uint32(tamPagina)

		// Obtener contenido de la página (desde caché o memoria)
		contenido, err := cache.ObtenerPagina(pcb.PID, pagina, mmu)
		if err != nil {
			Logger.Error("Fallo al obtener página en WRITE: %v", err)
			return
		}

		// Escribir el dato en el offset correspondiente
		if int(offset) >= len(contenido) {
			Logger.Error("WRITE: offset fuera de rango")
			return
		}

		// Validación de espacio
		if int(offset)+len(dato) > len(contenido) {
			Logger.Error("WRITE: el dato no entra en la página desde el offset indicado")
			return
		}
		// Escritura del string en la página
		for i := 0; i < len(dato); i++ {
			contenido[int(offset)+i] = dato[i]
		}

		//escribimos en memoria
		mmu.EscribirEnMemoria(dirFisica, contenido)
		// Marcar entrada como modificada
		for i := range cache.Entradas {
			entrada := &cache.Entradas[i]
			if entrada.PID == pcb.PID && entrada.Pagina == pagina {
				entrada.Modificado = true
				break
			}
		}

		Logger.Info("PID:%d - Acción: Write - Dirección Física: %d - Valor: %d", pcb.PID, dirFisica, dato)
		slog.Info(fmt.Sprintf("PID %d escribe '%s' en dirección física %d", pcb.PID, dato, dirFisica))

		pcb.PC++

	case "READ":
		if len(inst.Args) < 1 {
			Logger.Error("READ mal formada")
			slog.Error("READ mal formada")
			return
		}

		// Parsear dirección lógica
		dirLogica, err := strconv.ParseUint(inst.Args[0], 10, 32)
		if err != nil {
			Logger.Error("READ: dirección inválida")
			slog.Error("READ: dirección inválida")
			return
		}

		dirLogicaUint := uint32(dirLogica)

		// Traducción a dirección física
		dirFisica, err := mmu.Traducir(pcb.PID, dirLogicaUint)
		if err != nil {
			Logger.Error(fmt.Sprintf("Fallo en traducción de READ: %v", err))
			return
		}

		// Si caché desactivada → leer directo desde Memoria
		if cache.MaxEntradas == 0 {
			valor, err := mmu.LeerDeMemoria(dirFisica)
			if err != nil {
				Logger.Error("READ directa falló: %v", err)
				return
			}

			Logger.Info("PID:%d - Acción: Read - Dirección Física: %d - Valor: %d", pcb.PID, dirFisica, valor)
			slog.Info(fmt.Sprintf("PID %d lee '%c' desde dirección física %d", pcb.PID, valor, dirFisica))

			pcb.PC++
			return
		}

		// Si caché está activa
		tamPagina := mmu.TamPagina
		pagina := dirLogicaUint / uint32(tamPagina)
		offset := dirLogicaUint % uint32(tamPagina)

		contenido, err := cache.ObtenerPagina(pcb.PID, pagina, mmu)
		if err != nil {
			Logger.Error("Fallo al obtener página en READ: %v", err)
			return
		}

		if int(offset) >= len(contenido) {
			Logger.Error("READ: offset fuera de rango")
			return
		}

		valor := contenido[offset]

		Logger.Info("PID:%d - Acción: Read - Dirección Física: %d - Valor: %v", pcb.PID, dirFisica, valor)
		slog.Info(fmt.Sprintf("PID %d lee '%c' desde dirección física %d", pcb.PID, valor, dirFisica))

		pcb.PC++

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

		err = hacerSyscall("IO", payload) //al ser una sysc, le mando un payload a kernel para que el se encargue de este I/O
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

	case "DUMP_MEMORY": //memoria crea un archivo .dmp y vuelca una copia del contenido del proceso que estaba en memoria al momento del fallo.
		//acá mando un post(sysc) a kernel, informando de que se ejecuto DUMP_MEMORY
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

		proceso.TERMINADO = true

	case "EXIT": //se avisa a Kernel de que se ejecuto sysc, aviso eso con postrequest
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
type Config struct {
	PortCPU          int    `json:"port_cpu"` //(Usualmente el 8000)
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
	//SizePage         int    `json:"page_size"`
}

func cargarConfig(path string) (Config, error) {
	/*var configL Config

	file, err := os.ReadFile(path)

	if err != nil {
		return configL, err
	}

	err = json.Unmarshal(file, &configL)
	if err != nil {
		return configL, err
	}

	return configL, nil*/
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

// Pedir tamaño a memoria
func ObtenerTamPaginaDesdeMemoria() (uint32, error) {
	slog.Info("Adento ConfigM", "puerto", configM.PortMemory)
	url := fmt.Sprintf("http://%s:%d/tam_pagina", configM.IPMemory, configM.PortMemory)
	resp, err := http.Get(url)
	if err != nil {
		Logger.Info("error de conexión con memoria: %v", err)
		return 0, fmt.Errorf("error de conexión con memoria: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		Logger.Info("respuesta no válida de memoria: %s", resp.Status)
		return 0, fmt.Errorf("respuesta no válida de memoria: %s", resp.Status)
	}

	var respuesta struct {
		TamPagina uint32 `json:"tam_pagina"`
	}

	err = json.NewDecoder(resp.Body).Decode(&respuesta)
	if err != nil {
		Logger.Info("error parseando JSON: %v", err)
		return 0, fmt.Errorf("error parseando JSON: %v", err)
	}

	return respuesta.TamPagina, nil
}

// --------------------------------------------------------------------------
// MAIN
func main() {

	/*CREAR ARCHIVO DE LOGS*/
	InitLogger("cpu.log")

	//ENDPOINTS
	http.HandleFunc("/dispatch", handleDispatch)   //localhost:123.99.900:8080/dispatch
	http.HandleFunc("/interrupt", handleInterrupt) //localhost:123.99.900:8080/interrupt
	id := flag.Int("id", 0, "ID de la CPU")
	puerto := flag.Int("puerto", 0, "Puerto donde escucha esta CPU")
	configF := flag.String("archivoConfig", "", "Archivo donde lee esta CPU")
	flag.Parse()

	if *puerto == 0 || *id == 0 || *configF == "" {
		Logger.Info("Faltan argumentos obligatorios", "id", *id, "puerto", *puerto, "archivo congif", *configF)
		slog.Error("Faltan argumentos obligatorios", "id", *id, "puerto", *puerto)
		os.Exit(1)
	}

	//cargamos config
	conf, err := cargarConfig(*configF)
	if err != nil {
		slog.Error("Error loading config", "error", err)
		return
	}
	configM = conf
	if err != nil {
		slog.Error("El archivo de configuración no fue cargado correctamente.")
	}

	//acá pedimos el tamaño de pagina a memoria y lo cargamos
	tamPagina, err := ObtenerTamPaginaDesdeMemoria()
	if err != nil {
		log.Fatalf("No se pudo obtener el tamaño de página desde Memoria: %v", err)
	}

	//creamos variables mmu,tlb,cache
	mmu = &MMU{
		TLB: &TLB{
			Entradas:    make([]EntradaTLB, 0),
			MaxEntradas: configM.TLBEntries,
			Reemplazo:   configM.TLBReplacement,
		},
		TamPagina: tamPagina,
	}
	cache = &CachePaginas{
		Entradas:     make([]EntradaCache, 0),
		MaxEntradas:  configM.CacheEntries,
		Reemplazo:    configM.CacheReplacement,
		punteroClock: 0,
		Delay:        time.Millisecond * time.Duration(configM.CacheDelay),
	}

	//cargamos y enviamos handshake
	cpuData := map[string]interface{}{
		"Id":     *id,
		"Ip":     configM.IPCPU,
		"Puerto": *puerto,
	}

	jsonData, _ := json.Marshal(cpuData)
	url := fmt.Sprintf("http://%s:%d/crearCPU/", configM.IPKernel, configM.PortKernel)

	resp, err := http.Post(url, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		slog.Error("Error al enviar handshake de CPU al Kernel", "error", err)
		Logger.Info("Error al enviar handshake de CPU al Kernel", "error", err)
		return
	}
	defer resp.Body.Close()
	slog.Info("Handshake de CPU enviado al Kernel", "respuesta", resp.Status)
	Logger.Info("Handshake de CPU enviado al Kernel", "respuesta", resp.Status)

	slog.Info("Servidor de CPU iniciado", "puerto", puerto)
	Logger.Info("Servidor de CPU iniciado", "puerto", puerto)
	addr := fmt.Sprintf(":%d", *puerto)
	err = http.ListenAndServe(addr, nil)
	if err != nil {
		Logger.Error("Error al iniciar el servidor de CPU", "error", err)
		slog.Error("Error al iniciar el servidor de CPU", "error", err)
	}
}
