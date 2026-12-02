// Travel objects: trips, itineraries and the Global Watch risk bridge.

package sphere

import (
	"time"
)

// TripObject models full persistent trips with Global Watch intelligence bridge.
type TripObject struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`       // e.g. "Reise Japan 2027"
	Destination  string   `json:"destination"` // e.g. "Tokyo, Japan"
	Destinations []string `json:"destinations,omitempty"`
	// Latitude/Longitude are the trip's optional destination coordinates. They are pointers
	// so an absent coordinate is distinguishable from the valid coordinate 0,0 ("Null
	// Island"): a zero float64 would claim a real place nobody entered. Both are nil for
	// every record written before the field existed, so old trips load unchanged. Range
	// validation (-90..90 / -180..180) lives in sphere/travel, not here.
	Latitude         *float64            `json:"latitude,omitempty"`
	Longitude        *float64            `json:"longitude,omitempty"`
	StartDate        string              `json:"start_date"` // YYYY-MM-DD
	EndDate          string              `json:"end_date"`   // YYYY-MM-DD
	DurationDays     int                 `json:"duration_days"`
	BudgetTotalEUR   float64             `json:"budget_total_eur"`
	BudgetSpentEUR   float64             `json:"budget_spent_eur"`
	Currency         string              `json:"currency"` // EUR, USD, JPY, etc.
	Status           string              `json:"status"`   // "planning", "booked", "active", "completed", "cancelled"
	ItineraryDays    []TripDayItinerary  `json:"itinerary_days,omitempty"`
	LodgingOptions   []TripLodging       `json:"lodging_options,omitempty"`
	FlightOptions    []TripFlight        `json:"flight_options,omitempty"`
	Checklist        []TripChecklistItem `json:"checklist,omitempty"`
	TravelDocuments  []TripDocument      `json:"travel_documents,omitempty"`
	GlobalWatchRisks []GlobalWatchImpact `json:"global_watch_risks,omitempty"`
	WeatherSummary   string              `json:"weather_summary,omitempty"`
	Notes            string              `json:"notes,omitempty"`
	CreatedAt        time.Time           `json:"created_at"`
	UpdatedAt        time.Time           `json:"updated_at"`
}

type TripDayItinerary struct {
	DayNumber  int        `json:"day_number"`
	Date       string     `json:"date"` // YYYY-MM-DD
	Location   string     `json:"location"`
	Title      string     `json:"title"`
	Highlights []string   `json:"highlights,omitempty"`
	Schedule   []TripSlot `json:"schedule,omitempty"`
	BudgetEst  float64    `json:"budget_est,omitempty"`
}

type TripSlot struct {
	Time       string  `json:"time"` // "09:00"
	Activity   string  `json:"activity"`
	Location   string  `json:"location,omitempty"`
	CostEUR    float64 `json:"cost_eur,omitempty"`
	BookingRef string  `json:"booking_ref,omitempty"`
	Confirmed  bool    `json:"confirmed"`
}

type TripLodging struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Location      string  `json:"location"`
	PricePerNight float64 `json:"price_per_night"`
	TotalPrice    float64 `json:"total_price"`
	Rating        float64 `json:"rating,omitempty"`
	Status        string  `json:"status"` // "candidate", "reserved", "booked"
	URL           string  `json:"url,omitempty"`
	Notes         string  `json:"notes,omitempty"`
}

type TripFlight struct {
	ID        string  `json:"id"`
	Airline   string  `json:"airline"`
	FlightNo  string  `json:"flight_no,omitempty"`
	Departure string  `json:"departure"` // "FRA 14:00"
	Arrival   string  `json:"arrival"`   // "HND 08:30+1"
	Date      string  `json:"date"`
	PriceEUR  float64 `json:"price_eur"`
	IsDirect  bool    `json:"is_direct"`
	Status    string  `json:"status"` // "candidate", "booked"
	URL       string  `json:"url,omitempty"`
}

type TripChecklistItem struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	Completed bool   `json:"completed"`
	Category  string `json:"category,omitempty"` // "documents", "packing", "booking", "health"
}

type TripDocument struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Type     string `json:"type"` // "passport", "visa", "ticket", "insurance", "booking_confirmation"
	FilePath string `json:"file_path,omitempty"`
	Notes    string `json:"notes,omitempty"`
}

type GlobalWatchImpact struct {
	AlertID         string    `json:"alert_id"`
	Region          string    `json:"region"`
	Signal          string    `json:"signal"`
	Confidence      string    `json:"confidence"` // "HIGH", "MEDIUM", "LOW"
	PotentialImpact string    `json:"potential_impact"`
	AffectedDates   string    `json:"affected_dates"`
	SourceCount     int       `json:"source_count"`
	Severity        string    `json:"severity"` // "NORMAL", "WATCH", "ELEVATED", "CRITICAL"
	DetectedAt      time.Time `json:"detected_at"`
	Dismissed       bool      `json:"dismissed"`
}
