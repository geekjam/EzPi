package agent

import (
	"sync"

	"github.com/geekjam/ezpi/internal/pi"
)

// Queue holds steering and follow-up messages injected between turns. v1 does
// not expose steering keys yet; the queue is the extension point for them.
type Queue struct {
	mu       sync.Mutex
	messages []pi.Message
}

// NewQueue returns an empty queue.
func NewQueue() *Queue { return &Queue{} }

// Push appends a user text message.
func (q *Queue) Push(text string) {
	q.PushWithImages(text, nil)
}

// PushWithImages appends a user message with attached images (task 041). An
// empty text with images still queues the message.
func (q *Queue) PushWithImages(text string, images []Image) {
	if text == "" && len(images) == 0 {
		return
	}
	message := userMessage(text, images)
	if len(message.Content) == 0 {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.messages = append(q.messages, message)
}

// Pop removes and returns the oldest message.
func (q *Queue) Pop() (pi.Message, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.messages) == 0 {
		return pi.Message{}, false
	}
	message := q.messages[0]
	q.messages = q.messages[1:]
	return message, true
}

// Len reports how many messages are waiting.
func (q *Queue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.messages)
}
