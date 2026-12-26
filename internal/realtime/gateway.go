// Package realtime serves tracking over WebSocket.
//
// TODO:
//   - snapshot on connect, then status, location and ETA
//   - ping every 15 s; drop oldest location messages for slow clients
//   - recalculate ETA at most every 15 s; close on DELIVERED or CANCELLED
package realtime
