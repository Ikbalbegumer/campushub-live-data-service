package stream

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

type Event struct {
	Timestamp string `json:"timestamp"`
	UserID    string `json:"userId"`
	EventID   string `json:"eventId"`
	Action    string `json:"action"`
}

type Controller struct {
	mu      sync.Mutex
	running bool
	rate    int
	rateCh  chan int
}

func NewController(defaultRate int) *Controller {
	if defaultRate <= 0 {
		defaultRate = 50
	}
	return &Controller{
		running: true,
		rate:    defaultRate,
		rateCh:  make(chan int, 1),
	}
}

func (c *Controller) Start(newRate int) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.running = true
	if newRate > 0 {
		if newRate > 500 {
			newRate = 500
		}
		c.rate = newRate
		// Kanalda eski hız varsa temizle, yenisini koy
		select {
		case <-c.rateCh:
		default:
		}
		c.rateCh <- c.rate
	}
	return c.rate
}

func (c *Controller) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.running = false
}

func (c *Controller) Status() (bool, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running, c.rate
}

// StartDataStream CSV'yi okur, bitince başa döner ve kanala saniyede 'rate' kadar veri pompalar
func (c *Controller) StartDataStream(filepath string, outChan chan<- Event) {
	file, err := os.Open(filepath)
	if err != nil {
		fmt.Printf("Hata: Veri dosyası açılamadı: %v\n", err)
		return
	}
	defer file.Close()

	reader := csv.NewReader(file)
	_, _ = reader.Read() // Başlık satırını atla

	_, currentRate := c.Status()
	ticker := time.NewTicker(time.Second / time.Duration(currentRate))
	defer ticker.Stop()

	fmt.Printf("Veri akışı saniyede %d kayıt hızıyla başlatıldı...\n", currentRate)

	sentCount := 0

	for {
		select {
		case newRate := <-c.rateCh:
			ticker.Reset(time.Second / time.Duration(newRate))
			fmt.Printf("Akış hızı güncellendi: %d olay/sn\n", newRate)

		case <-ticker.C:
			running, _ := c.Status()
			if !running {
				continue
			}

			record, err := reader.Read()
			if err == io.EOF {
				// Dosya bitince başa dön
				if _, seekErr := file.Seek(0, io.SeekStart); seekErr != nil {
					fmt.Printf("Dosya başa sarılamadı: %v\n", seekErr)
					continue
				}
				reader = csv.NewReader(file)
				_, _ = reader.Read() // Başlık satırını tekrar atla
				fmt.Println("Veri dosyası bitti, başa dönülüyor...")
				continue
			}
			if err != nil || len(record) < 4 {
				continue
			}

			action := record[3]
			sentCount++
			// Veri setinde CANCEL az/yoksa her 15 olayda bir CANCEL üret
			if sentCount%15 == 0 {
				action = "CANCEL"
			}

			event := Event{
				Timestamp: record[0],
				UserID:    record[1],
				EventID:   record[2],
				Action:    action,
			}

			outChan <- event
		}
	}
}