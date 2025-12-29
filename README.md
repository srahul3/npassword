# USB Serial Communication Web Application

A Go-based web application that provides a user-friendly interface to interact with USB serial devices. The application allows you to:
- Detect and list available USB serial devices
- Connect to selected devices
- Send data over serial communication through a web form

## Features

- 🔌 **USB Device Detection**: Automatically discovers USB serial devices connected to your system
- 🌐 **Web Interface**: Clean, modern UI accessible through any web browser
- 📝 **Data Input Form**: Modal form for entering and sending data to serial devices
- ⚙️ **Configurable Baud Rate**: Set custom baud rates for serial communication (default: 9600)
- 🔄 **Real-time Updates**: Refresh device list on demand
- 📡 **RESTful API**: JSON-based API for device management and communication

## Screenshots

### Main Interface
![USB Serial Communication Interface](https://github.com/user-attachments/assets/f44a2bc6-5390-4542-bc18-e11f55b68cf0)

### Send Data Form
![Send Data Modal](https://github.com/user-attachments/assets/035d4a59-3fb2-47f4-8477-86e358beadc8)

## Requirements

- Go 1.16 or higher
- USB serial device (e.g., Arduino, USB-to-serial adapter)

## Installation

1. Clone the repository:
```bash
git clone https://github.com/srahul3/npassword.git
cd npassword
```

2. Install dependencies:
```bash
go mod download
```

3. Build the application:
```bash
go build -o npassword
```

## Usage

1. Start the web server:
```bash
./npassword
```

By default, the server starts on port 8080. You can customize the port using the `PORT` environment variable:
```bash
PORT=3000 ./npassword
```

2. Open your web browser and navigate to:
```
http://localhost:8080
```

3. Using the application:
   - Click **Refresh Devices** to scan for available USB serial devices
   - Select a device from the list
   - Set the desired baud rate (default is 9600)
   - Click **Connect** to establish connection
   - Once connected, click **Open Send Data Form** to open the data input form
   - Enter your data and click **Send** to transmit over serial communication
   - Click **Disconnect** when finished

## API Endpoints

The application exposes the following REST API endpoints:

### GET `/api/devices`
Returns a list of available USB serial devices.

**Response:**
```json
[
  {
    "name": "ttyUSB0",
    "path": "/dev/ttyUSB0"
  }
]
```

### POST `/api/connect`
Connect to a specific device.

**Request:**
```json
{
  "devicePath": "/dev/ttyUSB0",
  "baudRate": 9600
}
```

**Response:**
```json
{
  "status": "connected",
  "device": "/dev/ttyUSB0",
  "message": "Successfully connected to device"
}
```

### POST `/api/send`
Send data to the connected serial device.

**Request:**
```json
{
  "data": "Hello Serial Device!"
}
```

**Response:**
```json
{
  "status": "sent",
  "bytes_sent": 20,
  "message": "Data sent successfully",
  "data": "Hello Serial Device!"
}
```

### POST `/api/disconnect`
Disconnect from the current device.

**Response:**
```json
{
  "status": "disconnected",
  "message": "Device disconnected successfully"
}
```

## Development

### Project Structure
```
.
├── main.go          # Main application with HTTP server and serial handlers
├── go.mod           # Go module dependencies
├── go.sum           # Go module checksums
└── README.md        # This file
```

### Dependencies
- [go.bug.st/serial](https://github.com/bugst/go-serial) - Cross-platform serial port library for Go

## Troubleshooting

### No devices found
- Ensure your USB serial device is properly connected
- On Linux, you may need appropriate permissions to access serial ports:
  ```bash
  sudo usermod -a -G dialout $USER
  ```
  (Log out and back in for changes to take effect)

### Connection failed
- Verify the device is not already in use by another application
- Check that the baud rate matches your device's configuration
- Ensure you have read/write permissions for the device

## License

This project is licensed under the GNU General Public License v3.0 - see the [LICENSE](LICENSE) file for details.

## Contributing

Contributions are welcome! Please feel free to submit a Pull Request.