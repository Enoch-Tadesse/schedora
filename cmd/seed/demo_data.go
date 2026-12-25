package main

// The demo's businesses and people. Every name, phone number and document is
// made up.

type demoService struct {
	name, description string
	minutes, buffer   int
	birr              int64
	sensitive         bool
	options           []demoOption
}

type demoOption struct {
	name    string
	minutes int
	birr    int64
}

type demoBusiness struct {
	slug, name, category, description string
	owner, phone                      string
	lat, lng                          float64
	landmark, subCity                 string
	staff                             []string
	opens, closes                     string
	days                              int // open this many days from Monday
	cutoffHours                       int
	services                          []demoService
}

var demoBusinesses = []demoBusiness{
	{
		slug: "selam-spa", name: "Selam Spa & Beauty", category: "spa",
		description: "A quiet hour off the Bole road: massage, facials and coffee afterwards.",
		owner:       "Selam Tadesse", phone: "+251900000101", lat: 9.0036, lng: 38.7812,
		landmark: "Third floor of the building next to Friendship Mall", subCity: "Bole",
		staff: []string{"Mahlet", "Sosina", "Betty"}, opens: "10:00", closes: "20:00", days: 7, cutoffHours: 12,
		services: []demoService{
			{name: "Full body massage", description: "Warm oil, medium pressure.", minutes: 60, buffer: 15, birr: 1200, options: []demoOption{{"Hot stones", 15, 300}, {"30 minutes longer", 30, 500}}},
			{name: "Facial", description: "Cleanse, steam and mask.", minutes: 45, buffer: 10, birr: 850},
			{name: "Manicure and pedicure", minutes: 75, buffer: 10, birr: 700},
		},
	},
	{
		slug: "entoto-dental", name: "Entoto Dental Clinic", category: "clinic",
		description: "Check-ups, cleaning and fillings by two dentists. Bring earlier X-rays if you have them.",
		owner:       "Dr. Yared Mengistu", phone: "+251900000102", lat: 9.0301, lng: 38.7612,
		landmark: "Opposite the St. George Cathedral gate", subCity: "Arada",
		staff: []string{"Dr. Yared", "Dr. Helen"}, opens: "08:30", closes: "17:30", days: 6, cutoffHours: 24,
		services: []demoService{
			{name: "Dental check-up", description: "Examination and advice.", minutes: 30, buffer: 5, birr: 600, sensitive: true},
			{name: "Scaling and polishing", minutes: 45, buffer: 10, birr: 1500, sensitive: true, options: []demoOption{{"Fluoride treatment", 10, 400}}},
			{name: "Filling", minutes: 60, buffer: 10, birr: 2200, sensitive: true},
		},
	},
	{
		slug: "kazanchis-barbershop", name: "Kazanchis Barbershop", category: "barber",
		description: "Fades, beards and football talk. Open late.",
		owner:       "Robel Hailu", phone: "+251900000103", lat: 9.0172, lng: 38.7698,
		landmark: "Behind the Elilly hotel, blue door", subCity: "Kirkos",
		staff: []string{"Robel", "Natnael", "Fitsum"}, opens: "09:00", closes: "21:00", days: 7, cutoffHours: 3,
		services: []demoService{
			{name: "Skin fade", minutes: 40, buffer: 5, birr: 350, options: []demoOption{{"Beard line-up", 10, 100}, {"Hot towel", 5, 80}}},
			{name: "Classic haircut", minutes: 30, buffer: 5, birr: 250},
			{name: "Beard trim", minutes: 20, buffer: 5, birr: 150},
		},
	},
	{
		slug: "abyssinia-nails", name: "Abyssinia Nails", category: "salon",
		description: "Gel, acrylic and henna. Walk in with a photo, leave with it on your nails.",
		owner:       "Ruth Abebe", phone: "+251900000104", lat: 8.9951, lng: 38.7886,
		landmark: "Ground floor of the Medhanialem mall", subCity: "Bole",
		staff: []string{"Ruth", "Kidist"}, opens: "10:00", closes: "19:00", days: 6, cutoffHours: 6,
		services: []demoService{
			{name: "Gel manicure", minutes: 60, buffer: 10, birr: 650, options: []demoOption{{"Nail art", 20, 250}}},
			{name: "Acrylic set", minutes: 90, buffer: 10, birr: 1300},
			{name: "Bridal henna", description: "Hands and feet, drawn to your design.", minutes: 120, buffer: 15, birr: 2800},
		},
	},
	{
		slug: "lideta-physio", name: "Lideta Physiotherapy", category: "clinic",
		description: "Back pain, sports injuries and rehabilitation after surgery.",
		owner:       "Dr. Meseret Wolde", phone: "+251900000105", lat: 9.0098, lng: 38.7349,
		landmark: "Beside the Lideta light rail station", subCity: "Lideta",
		staff: []string{"Dr. Meseret", "Amanuel"}, opens: "08:00", closes: "18:00", days: 6, cutoffHours: 24,
		services: []demoService{
			{name: "First assessment", minutes: 60, buffer: 10, birr: 1100, sensitive: true},
			{name: "Follow-up session", minutes: 45, buffer: 10, birr: 800, sensitive: true},
		},
	},
	{
		slug: "bright-minds", name: "Bright Minds Tutoring", category: "tutor",
		description: "Maths, physics and English for grades 7 to 12, one to one.",
		owner:       "Daniel Kassa", phone: "+251900000106", lat: 9.0227, lng: 38.8021,
		landmark: "Second floor above the Megenagna stationery shop", subCity: "Yeka",
		staff: []string{"Daniel", "Feven", "Michael"}, opens: "14:00", closes: "20:00", days: 6, cutoffHours: 12,
		services: []demoService{
			{name: "Maths lesson", minutes: 60, birr: 400, options: []demoOption{{"Exam practice", 30, 200}}},
			{name: "Physics lesson", minutes: 60, birr: 450},
			{name: "English conversation", minutes: 45, birr: 300},
		},
	},
	{
		slug: "sarbet-braids", name: "Sarbet Braids & Curls", category: "salon",
		description: "Shuruba, box braids and natural hair care.",
		owner:       "Genet Alemayehu", phone: "+251900000107", lat: 8.9969, lng: 38.7338,
		landmark: "Next to the Sarbet Total station", subCity: "Nifas Silk-Lafto",
		staff: []string{"Genet", "Hirut"}, opens: "09:00", closes: "19:00", days: 6, cutoffHours: 24,
		services: []demoService{
			{name: "Shuruba", description: "Traditional cornrows.", minutes: 90, buffer: 10, birr: 700},
			{name: "Box braids", description: "Hair included.", minutes: 240, buffer: 15, birr: 2400},
			{name: "Wash and treatment", minutes: 45, buffer: 10, birr: 450},
		},
	},
	{
		slug: "megenagna-spa", name: "Megenagna Wellness", category: "spa",
		description: "Steam, sauna and sports massage.",
		owner:       "Tewodros Bekele", phone: "+251900000108", lat: 9.0199, lng: 38.8005,
		landmark: "Behind the Megenagna roundabout, first gate", subCity: "Yeka",
		staff: []string{"Aster", "Yohannes"}, opens: "09:00", closes: "21:00", days: 7, cutoffHours: 6,
		services: []demoService{
			{name: "Sports massage", minutes: 60, buffer: 15, birr: 1000},
			{name: "Steam and sauna", minutes: 60, buffer: 15, birr: 500},
		},
	},
}

// Businesses whose applications wait for an admin.
var demoApplicants = []demoBusiness{
	{
		slug: "gerji-barbers", name: "Gerji Barbers", category: "barber",
		owner: "Mulugeta Assefa", phone: "+251900000109", lat: 8.9958, lng: 38.8172,
		landmark: "Across from the Gerji Mebrat Hail gate", subCity: "Bole",
		staff: []string{"Mulugeta"}, opens: "09:00", closes: "19:00", days: 6, cutoffHours: 6,
		services: []demoService{{name: "Haircut", minutes: 30, buffer: 5, birr: 250}},
	},
	{
		slug: "cmc-language-school", name: "CMC Language School", category: "tutor",
		owner: "Rediet Lemma", phone: "+251900000110", lat: 9.0211, lng: 38.8465,
		landmark: "Beside the CMC Michael church", subCity: "Yeka",
		staff: []string{"Rediet", "Paulos"}, opens: "13:00", closes: "19:00", days: 5, cutoffHours: 24,
		services: []demoService{{name: "Amharic for beginners", minutes: 60, birr: 500}},
	},
}

var demoCustomers = []string{
	"Hiwot Girma", "Yonas Haile", "Selamawit Assefa", "Bereket Tadesse", "Meklit Wolde", "Nahom Getachew",
	"Tigist Alemu", "Kaleb Mulugeta", "Eden Solomon", "Abel Fikru", "Saron Desta", "Biniam Tekle",
	"Lidya Worku", "Samson Ayele", "Marta Negash", "Elias Demissie", "Bethlehem Kebede", "Dagim Tesfaye",
}

// demoSlot is a time in a staff member's usual day.
type demoSlot struct {
	staff, at, service string
}

var boleDay = []demoSlot{
	{staffHanaID, "09:00", serviceCutID}, {staffHanaID, "10:00", serviceCutID}, {staffHanaID, "11:15", serviceCutID},
	{staffHanaID, "13:30", serviceCutID}, {staffHanaID, "14:30", serviceCutID}, {staffHanaID, "15:45", serviceCutID},
	{staffDawitID, "10:00", serviceCutID}, {staffDawitID, "11:00", serviceBeardID}, {staffDawitID, "11:30", serviceCutID},
	{staffDawitID, "13:00", serviceCutID}, {staffDawitID, "14:30", serviceCutID}, {staffDawitID, "15:30", serviceBeardID},
	{staffDawitID, "16:00", serviceCutID}, {staffDawitID, "17:30", serviceCutID},
}

var piassaDay = []demoSlot{
	{staffSamuelID, "09:00", serviceShaveID}, {staffSamuelID, "09:40", serviceShaveID}, {staffSamuelID, "11:00", serviceShaveID},
	{staffSamuelID, "13:20", serviceShaveID}, {staffSamuelID, "15:00", serviceShaveID}, {staffSamuelID, "16:20", serviceShaveID},
	{staffSamuelID, "18:00", serviceShaveID}, {staffLiyaID, "09:00", serviceColourID}, {staffLiyaID, "11:00", serviceColourID},
	{staffLiyaID, "14:00", serviceColourID}, {staffLiyaID, "16:30", serviceColourID}, {staffLiyaID, "18:30", serviceColourID},
}
