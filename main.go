package main

import (
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"go.bug.st/serial"
)

type Device struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type SerialMessage struct {
	Data string `json:"data"`
}

type App struct {
	mu         sync.RWMutex
	serialPort serial.Port
	devicePath string
	clients    map[*websocket.Conn]bool
	clientsMu  sync.RWMutex
	stopReader chan bool
	isReading  bool
}

var app = &App{
	clients:    make(map[*websocket.Conn]bool),
	stopReader: make(chan bool),
}

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true // Allow all origins for local development
	},
}

func main() {
	http.HandleFunc("/", handleIndex)
	http.HandleFunc("/api/devices", handleDevices)
	http.HandleFunc("/api/connect", handleConnect)
	http.HandleFunc("/api/send", handleSend)
	http.HandleFunc("/api/disconnect", handleDisconnect)
	http.HandleFunc("/ws", handleWebSocket)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	log.Printf("Starting server on port %s...\n", port)
	log.Fatal(http.ListenAndServe(":"+port, nil))
}

func handleIndex(w http.ResponseWriter, r *http.Request) {
	tmpl := template.Must(template.New("index").Parse(indexHTML))
	tmpl.Execute(w, nil)
}

func handleDevices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	ports, err := serial.GetPortsList()
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to get ports: %v", err), http.StatusInternalServerError)
		return
	}

	devices := make([]Device, 0)
	for _, port := range ports {
		devices = append(devices, Device{
			Name: filepath.Base(port),
			Path: port,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(devices)
}

func handleConnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		DevicePath string `json:"devicePath"`
		BaudRate   int    `json:"baudRate"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.BaudRate == 0 {
		req.BaudRate = 9600 // Default baud rate
	}

	app.mu.Lock()
	defer app.mu.Unlock()

	// Close existing connection if any
	if app.serialPort != nil {
		app.serialPort.Close()
		app.serialPort = nil
	}

	mode := &serial.Mode{
		BaudRate: req.BaudRate,
	}

	port, err := serial.Open(req.DevicePath, mode)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to open port: %v", err), http.StatusInternalServerError)
		return
	}

	app.serialPort = port
	app.devicePath = req.DevicePath

	// Start reading from serial port
	app.stopReader = make(chan bool)
	app.isReading = true
	go app.readSerialData()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"status":  "connected",
		"device":  req.DevicePath,
		"message": "Successfully connected to device",
	})
}

func handleSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var msg SerialMessage
	if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	app.mu.RLock()
	port := app.serialPort
	app.mu.RUnlock()

	if port == nil {
		http.Error(w, "No device connected", http.StatusBadRequest)
		return
	}

	data := []byte(msg.Data)
	n, err := port.Write(data)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to write to serial port: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":     "sent",
		"bytes_sent": n,
		"message":    "Data sent successfully",
		"data":       msg.Data,
	})
}

func handleDisconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	app.mu.Lock()
	defer app.mu.Unlock()

	// Stop the reader goroutine
	if app.isReading {
		app.stopReader <- true
		app.isReading = false
	}

	if app.serialPort != nil {
		app.serialPort.Close()
		app.serialPort = nil
		app.devicePath = ""
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"status":  "disconnected",
		"message": "Device disconnected successfully",
	})
}

func handleWebSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("WebSocket upgrade error: %v", err)
		return
	}
	defer conn.Close()

	app.clientsMu.Lock()
	app.clients[conn] = true
	app.clientsMu.Unlock()

	log.Println("New WebSocket client connected")

	// Keep connection alive and handle disconnection
	defer func() {
		app.clientsMu.Lock()
		delete(app.clients, conn)
		app.clientsMu.Unlock()
		log.Println("WebSocket client disconnected")
	}()

	// Keep connection open and read messages (ping/pong)
	for {
		_, _, err := conn.ReadMessage()
		if err != nil {
			break
		}
	}
}

func (a *App) readSerialData() {
	buf := make([]byte, 128)

	for {
		select {
		case <-a.stopReader:
			log.Println("Stopping serial reader")
			return
		default:
			a.mu.RLock()
			port := a.serialPort
			a.mu.RUnlock()

			if port == nil {
				time.Sleep(100 * time.Millisecond)
				continue
			}

			// Set read timeout
			port.SetReadTimeout(100 * time.Millisecond)

			n, err := port.Read(buf)
			if err != nil {
				// Timeout is not a real error, just continue
				if err.Error() != "timeout" && err.Error() != "EOF" {
					log.Printf("Serial read error: %v", err)
				}
				continue
			}

			if n > 0 {
				data := string(buf[:n])
				log.Printf("Received from serial: %q", data)
				a.broadcastToClients(data)
			}
		}
	}
}

func (a *App) broadcastToClients(data string) {
	a.clientsMu.RLock()
	defer a.clientsMu.RUnlock()

	message := map[string]string{
		"type":      "serial_data",
		"data":      data,
		"timestamp": time.Now().Format("15:04:05.000"),
	}

	for client := range a.clients {
		err := client.WriteJSON(message)
		if err != nil {
			log.Printf("WebSocket write error: %v", err)
		}
	}
}

const indexHTML = `
<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <title>USB Serial Communication</title>
    <style>
        * {
            margin: 0;
            padding: 0;
            box-sizing: border-box;
        }
        
        body {
            font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Oxygen, Ubuntu, Cantarell, sans-serif;
            background: linear-gradient(135deg, #667eea 0%, #764ba2 100%);
            min-height: 100vh;
            display: flex;
            justify-content: center;
            align-items: center;
            padding: 20px;
        }
        
        .container {
            background: white;
            border-radius: 10px;
            box-shadow: 0 20px 60px rgba(0,0,0,0.3);
            padding: 40px;
            max-width: 600px;
            width: 100%;
        }
        
        h1 {
            color: #333;
            margin-bottom: 10px;
            font-size: 28px;
        }
        
        .subtitle {
            color: #666;
            margin-bottom: 30px;
            font-size: 14px;
        }
        
        .section {
            margin-bottom: 30px;
        }
        
        .section-title {
            font-size: 18px;
            font-weight: 600;
            color: #444;
            margin-bottom: 15px;
            display: flex;
            align-items: center;
            gap: 10px;
        }
        
        .status-indicator {
            width: 10px;
            height: 10px;
            border-radius: 50%;
            background: #ccc;
            margin-left: 10px;
            transition: background 0.3s;
        }
        
        .status-indicator.connected {
            background: #4CAF50;
            box-shadow: 0 0 10px #4CAF50;
        }
        
        .device-list {
            border: 1px solid #ddd;
            border-radius: 5px;
            max-height: 200px;
            overflow-y: auto;
            margin-bottom: 15px;
        }
        
        .device-item {
            padding: 12px 15px;
            cursor: pointer;
            border-bottom: 1px solid #eee;
            transition: background 0.2s;
        }
        
        .device-item:hover {
            background: #f5f5f5;
        }
        
        .device-item:last-child {
            border-bottom: none;
        }
        
        .device-item.selected {
            background: #e3f2fd;
            border-left: 4px solid #2196F3;
        }
        
        .device-name {
            font-weight: 500;
            color: #333;
        }
        
        .device-path {
            font-size: 12px;
            color: #888;
            margin-top: 3px;
        }
        
        .no-devices {
            padding: 30px;
            text-align: center;
            color: #999;
        }
        
        .form-group {
            margin-bottom: 20px;
        }
        
        label {
            display: block;
            margin-bottom: 8px;
            font-weight: 500;
            color: #555;
        }
        
        input[type="number"],
        textarea {
            width: 100%;
            padding: 12px;
            border: 1px solid #ddd;
            border-radius: 5px;
            font-size: 14px;
            font-family: inherit;
            transition: border-color 0.3s;
        }
        
        input[type="number"]:focus,
        textarea:focus {
            outline: none;
            border-color: #667eea;
        }
        
        textarea {
            resize: vertical;
            min-height: 100px;
        }
        
        .button-group {
            display: flex;
            gap: 10px;
            flex-wrap: wrap;
        }
        
        button {
            padding: 12px 24px;
            border: none;
            border-radius: 5px;
            font-size: 14px;
            font-weight: 600;
            cursor: pointer;
            transition: all 0.3s;
            flex: 1;
            min-width: 120px;
        }
        
        button:disabled {
            opacity: 0.5;
            cursor: not-allowed;
        }
        
        .btn-primary {
            background: #667eea;
            color: white;
        }
        
        .btn-primary:hover:not(:disabled) {
            background: #5568d3;
            transform: translateY(-2px);
            box-shadow: 0 4px 12px rgba(102, 126, 234, 0.4);
        }
        
        .btn-secondary {
            background: #6c757d;
            color: white;
        }
        
        .btn-secondary:hover:not(:disabled) {
            background: #5a6268;
        }
        
        .btn-success {
            background: #28a745;
            color: white;
        }
        
        .btn-success:hover:not(:disabled) {
            background: #218838;
            transform: translateY(-2px);
            box-shadow: 0 4px 12px rgba(40, 167, 69, 0.4);
        }
        
        .btn-danger {
            background: #dc3545;
            color: white;
        }
        
        .btn-danger:hover:not(:disabled) {
            background: #c82333;
        }
        
        .alert {
            padding: 12px 15px;
            border-radius: 5px;
            margin-top: 15px;
            display: none;
        }
        
        .alert.show {
            display: block;
            animation: slideIn 0.3s;
        }
        
        @keyframes slideIn {
            from {
                opacity: 0;
                transform: translateY(-10px);
            }
            to {
                opacity: 1;
                transform: translateY(0);
            }
        }
        
        .alert-success {
            background: #d4edda;
            color: #155724;
            border: 1px solid #c3e6cb;
        }
        
        .alert-error {
            background: #f8d7da;
            color: #721c24;
            border: 1px solid #f5c6cb;
        }
        
        .alert-info {
            background: #d1ecf1;
            color: #0c5460;
            border: 1px solid #bee5eb;
        }
        
        .hidden {
            display: none;
        }
        
        .loading {
            display: inline-block;
            width: 14px;
            height: 14px;
            border: 2px solid #f3f3f3;
            border-top: 2px solid #667eea;
            border-radius: 50%;
            animation: spin 1s linear infinite;
            margin-left: 8px;
        }
        
        @keyframes spin {
            0% { transform: rotate(0deg); }
            100% { transform: rotate(360deg); }
        }
        
        .modal {
            display: none;
            position: fixed;
            z-index: 1000;
            left: 0;
            top: 0;
            width: 100%;
            height: 100%;
            background: rgba(0, 0, 0, 0.5);
            animation: fadeIn 0.3s;
        }
        
        @keyframes fadeIn {
            from { opacity: 0; }
            to { opacity: 1; }
        }
        
        .modal.show {
            display: flex;
            justify-content: center;
            align-items: center;
        }
        
        .modal-content {
            background: white;
            padding: 30px;
            border-radius: 10px;
            max-width: 500px;
            width: 90%;
            box-shadow: 0 10px 40px rgba(0,0,0,0.3);
            animation: slideUp 0.3s;
        }
        
        @keyframes slideUp {
            from {
                opacity: 0;
                transform: translateY(50px);
            }
            to {
                opacity: 1;
                transform: translateY(0);
            }
        }
        
        .modal-header {
            margin-bottom: 20px;
        }
        
        .modal-title {
            font-size: 22px;
            color: #333;
        }
        
        .modal-body {
            margin-bottom: 20px;
        }
        
        .modal-footer {
            display: flex;
            gap: 10px;
            justify-content: flex-end;
        }
        
        .terminal {
            background: #1e1e1e;
            color: #00ff00;
            font-family: 'Courier New', monospace;
            font-size: 13px;
            padding: 15px;
            border-radius: 5px;
            max-height: 300px;
            overflow-y: auto;
            border: 1px solid #333;
        }
        
        .terminal-line {
            margin-bottom: 4px;
            word-wrap: break-word;
        }
        
        .terminal-timestamp {
            color: #888;
            margin-right: 8px;
        }
        
        .terminal-data {
            color: #00ff00;
        }
    </style>
</head>
<body>
    <div class="container">
        <h1>USB Serial Communication</h1>
        <p class="subtitle">Connect to USB serial devices and send data</p>
        
        <div class="section">
            <div class="section-title">
                Device Selection
                <span class="status-indicator" id="statusIndicator"></span>
            </div>
            <div class="device-list" id="deviceList">
                <div class="no-devices">Loading devices...</div>
            </div>
            <div class="form-group">
                <label for="baudRate">Baud Rate</label>
                <input type="number" id="baudRate" value="9600" placeholder="e.g., 9600">
            </div>
            <div class="button-group">
                <button class="btn-primary" id="refreshBtn" onclick="loadDevices()">
                    Refresh Devices
                </button>
                <button class="btn-success" id="connectBtn" onclick="connectDevice()" disabled>
                    Connect
                </button>
                <button class="btn-danger hidden" id="disconnectBtn" onclick="disconnectDevice()">
                    Disconnect
                </button>
            </div>
        </div>
        
        <div class="section">
            <div class="section-title">Send Data</div>
            <button class="btn-primary" id="openFormBtn" onclick="openSendDataModal()" disabled>
                Open Send Data Form
            </button>
        </div>
        
        <div class="section">
            <div class="section-title">
                Serial Monitor
                <button class="btn-secondary" style="margin-left: auto; padding: 6px 12px; font-size: 12px;" onclick="clearTerminal()">Clear</button>
            </div>
            <div class="terminal" id="terminal">
                <div class="terminal-line">Waiting for connection...</div>
            </div>
        </div>
        
        <div class="alert" id="alert"></div>
    </div>
    
    <!-- Send Data Modal -->
    <div class="modal" id="sendDataModal">
        <div class="modal-content">
            <div class="modal-header">
                <h2 class="modal-title">Send Data to Serial Device</h2>
            </div>
            <div class="modal-body">
                <div class="form-group">
                    <label for="dataToSend">Data to Send</label>
                    <textarea id="dataToSend" placeholder="Enter data to send over serial communication..."></textarea>
                </div>
            </div>
            <div class="modal-footer">
                <button class="btn-secondary" onclick="closeSendDataModal()">Cancel</button>
                <button class="btn-success" onclick="sendData()">Send</button>
            </div>
        </div>
    </div>
    
    <script>
        let selectedDevice = null;
        let isConnected = false;
        let ws = null;
        
        // Load devices on page load
        window.addEventListener('DOMContentLoaded', () => {
            loadDevices();
            connectWebSocket();
        });
        
        function connectWebSocket() {
            const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
            const wsUrl = ` + "`" + `${protocol}//${window.location.host}/ws` + "`" + `;
            
            ws = new WebSocket(wsUrl);
            
            ws.onopen = function() {
                console.log('WebSocket connected');
            };
            
            ws.onmessage = function(event) {
                const message = JSON.parse(event.data);
                if (message.type === 'serial_data') {
                    appendToTerminal(message.timestamp, message.data);
                }
            };
            
            ws.onerror = function(error) {
                console.error('WebSocket error:', error);
            };
            
            ws.onclose = function() {
                console.log('WebSocket closed, reconnecting...');
                setTimeout(connectWebSocket, 2000);
            };
        }
        
        function appendToTerminal(timestamp, data) {
            const terminal = document.getElementById('terminal');
            const line = document.createElement('div');
            line.className = 'terminal-line';
            line.innerHTML = ` + "`" + `<span class="terminal-timestamp">[${timestamp}]</span><span class="terminal-data">${escapeHtml(data)}</span>` + "`" + `;
            terminal.appendChild(line);
            terminal.scrollTop = terminal.scrollHeight;
        }
        
        function clearTerminal() {
            const terminal = document.getElementById('terminal');
            terminal.innerHTML = '<div class="terminal-line">Terminal cleared.</div>';
        }
        
        function escapeHtml(text) {
            const div = document.createElement('div');
            div.textContent = text;
            return div.innerHTML;
        }
        
        async function loadDevices() {
            const deviceList = document.getElementById('deviceList');
            const refreshBtn = document.getElementById('refreshBtn');
            
            refreshBtn.disabled = true;
            deviceList.innerHTML = '<div class="no-devices">Loading devices...</div>';
            
            try {
                const response = await fetch('/api/devices');
                if (!response.ok) {
                    throw new Error('Failed to fetch devices');
                }
                
                const devices = await response.json();
                
                if (devices.length === 0) {
                    deviceList.innerHTML = '<div class="no-devices">No USB serial devices found</div>';
                } else {
                    deviceList.innerHTML = '';
                    devices.forEach(device => {
                        const deviceItem = document.createElement('div');
                        deviceItem.className = 'device-item';
                        deviceItem.onclick = () => selectDevice(device);
                        deviceItem.innerHTML = ` + "`" + `
                            <div class="device-name">${device.name}</div>
                            <div class="device-path">${device.path}</div>
                        ` + "`" + `;
                        deviceList.appendChild(deviceItem);
                    });
                }
            } catch (error) {
                showAlert('Failed to load devices: ' + error.message, 'error');
                deviceList.innerHTML = '<div class="no-devices">Failed to load devices</div>';
            } finally {
                refreshBtn.disabled = false;
            }
        }
        
        function selectDevice(device) {
            selectedDevice = device;
            
            // Update UI
            document.querySelectorAll('.device-item').forEach(item => {
                item.classList.remove('selected');
            });
            event.currentTarget.classList.add('selected');
            
            document.getElementById('connectBtn').disabled = false;
            showAlert(` + "`" + `Selected device: ${device.name}` + "`" + `, 'info');
        }
        
        async function connectDevice() {
            if (!selectedDevice) {
                showAlert('Please select a device first', 'error');
                return;
            }
            
            const baudRate = parseInt(document.getElementById('baudRate').value) || 9600;
            const connectBtn = document.getElementById('connectBtn');
            
            connectBtn.disabled = true;
            
            try {
                const response = await fetch('/api/connect', {
                    method: 'POST',
                    headers: {
                        'Content-Type': 'application/json',
                    },
                    body: JSON.stringify({
                        devicePath: selectedDevice.path,
                        baudRate: baudRate
                    })
                });
                
                if (!response.ok) {
                    const errorText = await response.text();
                    throw new Error(errorText);
                }
                
                const result = await response.json();
                isConnected = true;
                
                // Update UI
                document.getElementById('statusIndicator').classList.add('connected');
                document.getElementById('connectBtn').classList.add('hidden');
                document.getElementById('disconnectBtn').classList.remove('hidden');
                document.getElementById('openFormBtn').disabled = false;
                
                showAlert(result.message, 'success');
            } catch (error) {
                showAlert('Failed to connect: ' + error.message, 'error');
                connectBtn.disabled = false;
            }
        }
        
        async function disconnectDevice() {
            try {
                const response = await fetch('/api/disconnect', {
                    method: 'POST'
                });
                
                if (!response.ok) {
                    throw new Error('Failed to disconnect');
                }
                
                const result = await response.json();
                isConnected = false;
                
                // Update UI
                document.getElementById('statusIndicator').classList.remove('connected');
                document.getElementById('connectBtn').classList.remove('hidden');
                document.getElementById('disconnectBtn').classList.add('hidden');
                document.getElementById('connectBtn').disabled = false;
                document.getElementById('openFormBtn').disabled = true;
                
                showAlert(result.message, 'success');
            } catch (error) {
                showAlert('Failed to disconnect: ' + error.message, 'error');
            }
        }
        
        function openSendDataModal() {
            if (!isConnected) {
                showAlert('Please connect to a device first', 'error');
                return;
            }
            
            document.getElementById('sendDataModal').classList.add('show');
            document.getElementById('dataToSend').value = '';
            document.getElementById('dataToSend').focus();
        }
        
        function closeSendDataModal() {
            document.getElementById('sendDataModal').classList.remove('show');
        }
        
        async function sendData() {
            const data = document.getElementById('dataToSend').value;
            
            if (!data) {
                showAlert('Please enter data to send', 'error');
                return;
            }
            
            try {
                const response = await fetch('/api/send', {
                    method: 'POST',
                    headers: {
                        'Content-Type': 'application/json',
                    },
                    body: JSON.stringify({
                        data: data
                    })
                });
                
                if (!response.ok) {
                    const errorText = await response.text();
                    throw new Error(errorText);
                }
                
                const result = await response.json();
                showAlert(` + "`" + `${result.message} (${result.bytes_sent} bytes)` + "`" + `, 'success');
                closeSendDataModal();
            } catch (error) {
                showAlert('Failed to send data: ' + error.message, 'error');
            }
        }
        
        function showAlert(message, type) {
            const alert = document.getElementById('alert');
            alert.className = ` + "`" + `alert alert-${type} show` + "`" + `;
            alert.textContent = message;
            
            setTimeout(() => {
                alert.classList.remove('show');
            }, 5000);
        }
        
        // Close modal when clicking outside
        window.onclick = function(event) {
            const modal = document.getElementById('sendDataModal');
            if (event.target === modal) {
                closeSendDataModal();
            }
        }
        
        // Close modal on Escape key
        document.addEventListener('keydown', function(event) {
            if (event.key === 'Escape') {
                closeSendDataModal();
            }
        });
    </script>
</body>
</html>
`
