// Package ratelimit counts requests in Redis and returns 429.
//
// TODO:
//   - login/register 10/min/IP; orders 60/min/customer
//   - pings 2/s/rider; support 5/min/customer; webhook exempt
//   - limits configurable
package ratelimit
