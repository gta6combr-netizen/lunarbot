package bot

import (
	"time"

	"nyxbot-go/internal/logger"

	"go.mau.fi/whatsmeow/types/events"
)

const (
	queueBufferSize = 256
	// Cada mensagem é tratada de forma sincrona dentro do worker: respostas de
	// IA, downloads e transcode de ffmpeg podem segurar um worker por varios
	// segundos. Com um pool pequeno (3), um comando lento segura os outros dois
	// e mensagens simples (.menu, .dado) ficam esperando na fila.
	queueWorkers = 16
)

func (c *Client) initQueue() {
	c.msgQueue = make(chan *events.Message, queueBufferSize)
	for i := 0; i < queueWorkers; i++ {
		go c.runWorker()
	}
}

func (c *Client) runWorker() {
	for evt := range c.msgQueue {
		c.safeHandleMessage(evt)
	}
}

func (c *Client) safeHandleMessage(evt *events.Message) {
	defer func() {
		if r := recover(); r != nil {
			logger.Red("[Queue] panic recuperado: %v", r)
		}
	}()
	c.handleMessage(evt)
}

func (c *Client) enqueueMessage(evt *events.Message) {
	if c.msgQueue == nil {
		go c.safeHandleMessage(evt)
		return
	}
	if evt != nil && evt.Info.ID != "" {
		c.enqMu.Lock()
		c.enqAt[evt.Info.ID] = time.Now()
		c.enqMu.Unlock()
	}
	select {
	case c.msgQueue <- evt:
	default:
		// Dropped: forget the enqueue timestamp too, or it leaks in enqAt.
		if evt.Info.ID != "" {
			c.enqMu.Lock()
			delete(c.enqAt, evt.Info.ID)
			c.enqMu.Unlock()
		}
		logger.Yellow("[Queue] fila cheia (%d), descartando mensagem %s", queueBufferSize, evt.Info.ID)
	}
}

// takeQueueDelay returns how long a message waited between enqueue and the
// moment a worker picked it up, and forgets the timestamp.
func (c *Client) takeQueueDelay(id string) time.Duration {
	if id == "" {
		return 0
	}
	c.enqMu.Lock()
	t, ok := c.enqAt[id]
	if ok {
		delete(c.enqAt, id)
	}
	c.enqMu.Unlock()
	if !ok {
		return 0
	}
	return time.Since(t)
}
