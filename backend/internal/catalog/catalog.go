// Package catalog holds the fixed values a customer attribute or an event can
// have. The seed writes only these values, and the rules that select an
// audience will accept only these values.
package catalog

// Version changes whenever a value below is added, removed or renamed. A
// stored answer of the model is reused only for the catalogue it was made for.
const Version = "1"

// Cities are the values of customers.city.
var Cities = []string{
	"İstanbul", "Ankara", "İzmir", "Bursa", "Antalya",
	"Adana", "Konya", "Gaziantep", "Kayseri", "Eskişehir",
}

// Categories are the values of customer_events.category.
var Categories = []string{"elektronik", "giyim", "ayakkabı", "ev ve yaşam", "kozmetik", "spor"}

// LoyaltyTiers are the values of customers.loyalty_tier, lowest first.
var LoyaltyTiers = []string{"standard", "silver", "gold", "platinum"}

// Languages are the values of customers.language.
var Languages = []string{"tr", "en"}
