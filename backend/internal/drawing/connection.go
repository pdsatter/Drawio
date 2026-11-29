package drawing

import (
	"time"

	"github.com/gorilla/websocket"
)

func (c *Client) Send() <-chan []byte {
	return c.send
}

func (c *Client) WriteMessage(messageType int, data []byte) error {
	return c.conn.WriteMessage(messageType, data)
}

func (c *Client) Ping() error {
	return c.conn.WriteControl(
		websocket.PingMessage,
		nil,
		time.Now().Add(10*time.Second),
	)
}

func (c *Client) Close() {
	_ = c.conn.Close()
}

func (c *Client) ReadMessage() (int, []byte, error) {
	return c.conn.ReadMessage()
}

func (c *Client) SetReadLimit(limit int64) {
	c.conn.SetReadLimit(limit)
}

func (c *Client) SetReadDeadline(deadline time.Time) error {
	return c.conn.SetReadDeadline(deadline)
}

func (c *Client) RefreshReadDeadline() {
	_ = c.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
}

func (c *Client) SetPongHandler(handler func(string) error) {
	c.conn.SetPongHandler(handler)
}