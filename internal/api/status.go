package api

import (
	"errors"
	"net/http"
	"time"

	"tomatolive/internal/auth"
	"tomatolive/internal/httpx"
	"tomatolive/internal/model"
	"tomatolive/internal/order"
)

var (
	errForbidden  = errors.New("not allowed for this user")
	errTransition = errors.New("status change not allowed now")
	errUnpaid     = errors.New("order is not paid")
)

// party reports whether the caller is connected to the order.
func party(c auth.Claims, o model.Order) bool {
	switch c.Role {
	case auth.Admin:
		return true
	case auth.Customer:
		return c.Subject == o.CustomerID
	case auth.Restaurant:
		return c.Subject == o.RestaurantID
	case auth.Rider:
		return c.Subject == o.RiderID
	}
	return false
}

// advancer says which role makes each forward move.
var advancer = map[order.Status]string{
	order.Accepted:  auth.Restaurant,
	order.Ready:     auth.Restaurant,
	order.PickedUp:  auth.Rider,
	order.Delivered: auth.Rider,
}

func (s server) updateStatus(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Status order.Status `json:"status"`
	}
	if !decode(w, r, &q) {
		return
	}
	if _, forward := advancer[q.Status]; !forward && q.Status != order.Cancelled {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_status", "unknown or unsettable status", nil)
		return
	}
	c := claims(r)
	// The check and the write happen under one lock.
	o, err := s.store.UpdateOrder(r.Context(), r.PathValue("id"), c.Subject, func(o *model.Order) error {
		if !party(c, *o) {
			return errForbidden
		}
		now := time.Now().UTC()
		if q.Status == order.Cancelled {
			if c.Role == auth.Rider {
				return errForbidden
			}
			if !order.CanCancel(order.Actor(c.Role), o.Status, o.AcceptedAt, now) {
				return errTransition
			}
			o.RefundNeeded = o.Paid
		} else {
			if advancer[q.Status] != c.Role {
				return errForbidden
			}
			if !order.CanAdvance(o.Status, q.Status) {
				return errTransition
			}
			if q.Status == order.Accepted {
				if !o.Paid {
					return errUnpaid
				}
				o.AcceptedAt = now
			}
		}
		if q.Status == order.Ready {
			o.WaitSince = now
		}
		o.Status = q.Status
		o.TimeUpdated = now // set by the server, never by the client
		return nil
	})
	switch {
	case errors.Is(err, model.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "order not found", nil)
	case errors.Is(err, errForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", err.Error(), nil)
	case errors.Is(err, errTransition), errors.Is(err, errUnpaid):
		httpx.WriteError(w, http.StatusConflict, "conflict", err.Error(), nil)
	case err != nil:
		internal(w, err)
	default:
		writeJSON(w, o)
	}
}
