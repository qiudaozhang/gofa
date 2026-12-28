package fake

import "errors"

// Inventory is an idempotent fake with injectable failures. Repeating a
// reservation for the same order id succeeds without deducting stock again.
type Inventory struct {
	Stock    int
	Reserved int
	seen     map[string]bool
	Fail     error
}

func NewInventory(stock int) *Inventory {
	return &Inventory{Stock: stock, seen: map[string]bool{}}
}

func (i *Inventory) Reserve(orderID string, sku string, quantity int) (bool, error) {
	if i.Fail != nil {
		return false, i.Fail
	}
	if i.seen[orderID] {
		return true, nil
	}
	if i.Stock < quantity {
		return false, nil
	}
	i.Stock -= quantity
	i.Reserved += quantity
	i.seen[orderID] = true
	return true, nil
}

func (i *Inventory) Available(sku string) int { return i.Stock }

// Repository records accepted orders and can inject a database failure.
type Repository struct {
	Saved []string
	Fail  error
}

func NewRepository() *Repository { return &Repository{} }

func (r *Repository) Save(orderID string, outcome string) error {
	if r.Fail != nil {
		return r.Fail
	}
	r.Saved = append(r.Saved, orderID+":"+outcome)
	return nil
}

var ErrDatabase = errors.New("database unavailable")

// FailNext switches the repository to a failing mode for fault tests.
func (r *Repository) FailNext(fail bool) {
	if fail {
		r.Fail = ErrDatabase
	} else {
		r.Fail = nil
	}
}
