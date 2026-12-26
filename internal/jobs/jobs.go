// Package jobs runs the outbox relay, Asynq handlers and sweeps.
//
// TODO:
//   - relay outbox rows to the queue; handlers must be idempotent
//   - 30 s offer expiry; recover READY orders with no offer
//   - cancel paid, unaccepted orders after 2 min
//   - cancel READY orders with no rider after 10 min
//   - during surge, serve oldest waiting orders first
package jobs
