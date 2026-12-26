// Package location ingests rider pings.
//
// TODO:
//   - GEOADD per ping; publish only if the rider has active orders
//   - every 5 s, mark riders offline after 60 s of silence
//   - offline before pickup: release slot, alert, redispatch, restart 10 min wait
//   - offline after pickup: keep assignment, alert
package location
