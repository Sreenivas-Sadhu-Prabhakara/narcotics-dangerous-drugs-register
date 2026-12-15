package register

import (
	"fmt"
	"sort"
	"strings"
)

// Drug is one line of the user's own drug list.
//
// This tool ships no drug list and no schedule classification. Which substances
// sit in which schedule is set by notification and changes; a list invented here
// would be wrong somewhere and would be believed anyway. So Schedule is free
// text the user types from the instrument in front of them, and ScheduleSource
// is where they say they got it. Neither is validated, checked against anything,
// or used in any calculation — they are printed back exactly as entered.
type Drug struct {
	// ID is the short code the register uses internally and in exports. It is
	// also what an entry stores, so it cannot be changed once entries exist.
	ID string `json:"id"`
	// Name, Strength and Form are the user's own description of the product.
	Name     string `json:"name"`
	Strength string `json:"strength"`
	Form     string `json:"form"`
	// Unit is the smallest unit this drug is counted in — "tablet", "capsule",
	// "ampoule", "mL", "patch", "mg". Every quantity in the register is in this
	// unit and the register will not let you change it once entries exist.
	Unit string `json:"unit"`
	// Schedule is the user's own classification, copied from whatever
	// instrument applies to them. This tool asserts none.
	Schedule string `json:"schedule"`
	// ScheduleSource is the user's note of where that classification came from:
	// a notification number, a circular, a date, a page.
	ScheduleSource string `json:"scheduleSource"`
	Notes          string `json:"notes"`
	// Retired takes a drug out of the lists you can record against without
	// removing it from the register's history. A drug with entries can never be
	// deleted, only retired.
	Retired bool `json:"retired"`
}

// NormaliseDrug trims the text and lower-cases the identifier, which is the
// only field the machine reads.
func NormaliseDrug(d Drug) Drug {
	d.ID = strings.ToLower(strings.TrimSpace(d.ID))
	d.Name = strings.TrimSpace(d.Name)
	d.Strength = strings.TrimSpace(d.Strength)
	d.Form = strings.TrimSpace(d.Form)
	d.Unit = strings.TrimSpace(d.Unit)
	d.Schedule = strings.TrimSpace(d.Schedule)
	d.ScheduleSource = strings.TrimSpace(d.ScheduleSource)
	d.Notes = strings.TrimSpace(d.Notes)
	return d
}

// Validate checks a drug line on its own. Uniqueness is checked by the register.
func (d Drug) Validate() error {
	if d.ID == "" {
		return fmt.Errorf("a drug needs a short code")
	}
	for _, r := range d.ID {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return fmt.Errorf("the short code %q may hold only letters, digits, hyphens and underscores", d.ID)
		}
	}
	if len(d.ID) > 48 {
		return fmt.Errorf("the short code %q is too long", d.ID)
	}
	if d.Name == "" {
		return fmt.Errorf("drug %q needs a name", d.ID)
	}
	if d.Unit == "" {
		return fmt.Errorf("drug %q needs a unit — the smallest thing you count it in, such as tablet, ampoule or mL", d.ID)
	}
	return nil
}

// Describe is the drug on one line, as the register prints it.
func (d Drug) Describe() string {
	parts := []string{d.Name}
	if d.Strength != "" {
		parts = append(parts, d.Strength)
	}
	if d.Form != "" {
		parts = append(parts, d.Form)
	}
	return strings.Join(parts, " ")
}

// DrugWarnings are the things worth saying about a drug line that are not
// reasons to refuse it. A classification with no stated source is the one that
// matters: a schedule nobody can trace is a schedule nobody can check.
func (d Drug) DrugWarnings() []string {
	var out []string
	if d.Schedule != "" && d.ScheduleSource == "" {
		out = append(out, fmt.Sprintf("%s is classified %q with no source recorded. Note which instrument or notification you took that from, so the next person can check it.", d.Name, d.Schedule))
	}
	return out
}

// Drugs returns the drug list in name order.
func (r *Register) Drugs() []Drug {
	out := append([]Drug(nil), r.DrugList...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Retired != out[j].Retired {
			return !out[i].Retired
		}
		if strings.EqualFold(out[i].Name, out[j].Name) {
			return out[i].ID < out[j].ID
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// Drug finds one drug by its short code.
func (r *Register) Drug(id string) (Drug, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, d := range r.DrugList {
		if d.ID == id {
			return d, true
		}
	}
	return Drug{}, false
}

// PutDrug adds a drug or replaces one, keeping the two fields the ledger
// depends on frozen once anything has been recorded against it. The short code
// is what entries point at and the unit is what their quantities are counted
// in, so changing either after the fact would restate entries that were already
// hashed — which is exactly what this register exists to prevent.
func (r *Register) PutDrug(in Drug) (Drug, error) {
	d := NormaliseDrug(in)
	if err := d.Validate(); err != nil {
		return Drug{}, err
	}
	for i, existing := range r.DrugList {
		if existing.ID != d.ID {
			continue
		}
		if r.EntryCount(d.ID) > 0 && !strings.EqualFold(existing.Unit, d.Unit) {
			return Drug{}, fmt.Errorf("%s is already recorded in %s; its unit cannot be changed to %s, because every quantity already in the register is counted in %s. Retire this drug and add a new line instead", existing.Name, existing.Unit, d.Unit, existing.Unit)
		}
		r.DrugList[i] = d
		return d, nil
	}
	r.DrugList = append(r.DrugList, d)
	return d, nil
}

// RetireDrug marks a drug as no longer in use. Nothing is removed.
func (r *Register) RetireDrug(id string, retired bool) error {
	id = strings.ToLower(strings.TrimSpace(id))
	for i, d := range r.DrugList {
		if d.ID == id {
			r.DrugList[i].Retired = retired
			return nil
		}
	}
	return fmt.Errorf("no drug with the short code %q is on the list", id)
}

// RemoveDrug deletes a drug line, and only if nothing has ever been recorded
// against it. A drug with history stays on the list for good — retire it.
func (r *Register) RemoveDrug(id string) error {
	id = strings.ToLower(strings.TrimSpace(id))
	if n := r.EntryCount(id); n > 0 {
		return fmt.Errorf("%d entries are recorded against %q, so it cannot be removed from the list. Retire it instead: the register keeps what was recorded", n, id)
	}
	for i, d := range r.DrugList {
		if d.ID == id {
			r.DrugList = append(r.DrugList[:i], r.DrugList[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("no drug with the short code %q is on the list", id)
}

// EntryCount is how many entries name this drug.
func (r *Register) EntryCount(drugID string) int {
	drugID = strings.ToLower(strings.TrimSpace(drugID))
	n := 0
	for _, e := range r.Entries {
		if e.DrugID == drugID {
			n++
		}
	}
	return n
}
