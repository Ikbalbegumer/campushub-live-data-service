package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"sync"

	"campushub-live-data/internal/stream"
	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

var (
	clients    = make(map[*websocket.Conn]bool)
	clientsMu  sync.Mutex
	broadcast  = make(chan stream.Event, 100)
	controller *stream.Controller
)

func enableCORS(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	return false
}

func healthHandler(w http.ResponseWriter, r *http.Request) {
	if enableCORS(w, r) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(`{"service":"live-data-service","status":"UP","version":"1.0.0"}`))
}

func startStreamHandler(w http.ResponseWriter, r *http.Request) {
	if enableCORS(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	newRate := 0
	var body struct {
		Rate int `json:"rate"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err == nil && body.Rate > 0 {
		newRate = body.Rate
	}
	if newRate == 0 {
		if q := r.URL.Query().Get("rate"); q != "" {
			if parsed, err := strconv.Atoi(q); err == nil && parsed > 0 {
				newRate = parsed
			}
		}
	}

	currentRate := controller.Start(newRate)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"status": "started",
		"rate":   currentRate,
	})
}

func stopStreamHandler(w http.ResponseWriter, r *http.Request) {
	if enableCORS(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	controller.Stop()
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"status":"stopped"}`))
}

func handleConnections(w http.ResponseWriter, r *http.Request) {
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("WebSocket upgrade hatası: %v", err)
		return
	}
	defer func() {
		clientsMu.Lock()
		delete(clients, ws)
		clientsMu.Unlock()
		ws.Close()
		log.Printf("İstemci bağlantısı kesildi.")
	}()

	clientsMu.Lock()
	clients[ws] = true
	clientsMu.Unlock()
	log.Printf("Yeni bir tarayıcı istemcisi bağlandı!")

	for {
		if _, _, err := ws.ReadMessage(); err != nil {
			break
		}
	}
}

func handleMessages() {
	for event := range broadcast {
		clientsMu.Lock()
		for client := range clients {
			if err := client.WriteJSON(event); err != nil {
				log.Printf("WebSocket yazma hatası: %v", err)
				client.Close()
				delete(clients, client)
			}
		}
		clientsMu.Unlock()
	}
}

func main() {
	fmt.Println("CampusHub Live Data Service başlatılıyor...")

	defaultRate := 50
	if envRate := os.Getenv("DEFAULT_RATE"); envRate != "" {
		if parsed, err := strconv.Atoi(envRate); err == nil && parsed > 0 {
			defaultRate = parsed
		}
	}

	dataFile := os.Getenv("DATA_FILE")
	if dataFile == "" {
		dataFile = "data/events_converted.csv"
	}

	controller = stream.NewController(defaultRate)

	http.HandleFunc("/health", healthHandler)
	http.HandleFunc("/stream/start", startStreamHandler)
	http.HandleFunc("/stream/stop", stopStreamHandler)
	http.HandleFunc("/ws", handleConnections)

	eventChan := make(chan stream.Event, 100)
	go controller.StartDataStream(dataFile, eventChan)

	go func() {
		for e := range eventChan {
			broadcast <- e
		}
	}()

	go handleMessages()

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	fmt.Printf("Sunucu :%s portunda dinleniyor...\n", port)
	if err := http.ListenAndServe(":"+port, nil); err != nil {
		log.Fatalf("Sunucu başlatılamadı: %v", err)
	}
}