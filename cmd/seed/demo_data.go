package main

// The demo's businesses and people. Every name, phone number and document is
// made up.

type demoService struct {
	name, description string
	minutes, buffer   int
	price             int64 // dollars
	sensitive         bool
	options           []demoOption
}

type demoOption struct {
	name    string
	minutes int
	price   int64
}

type demoBusiness struct {
	slug, name, category, description string
	owner, phone                      string
	lat, lng                          float64
	landmark, area                    string
	staff                             []string
	opens, closes                     string
	days                              int // open this many days from Monday
	cutoffHours                       int
	services                          []demoService
}

var demoBusinesses = []demoBusiness{
	{
		slug: "fernhollow-spa", name: "Fernhollow Spa", category: "spa",
		description: "A quiet hour off Broadway: massage, facials and tea afterwards.",
		owner:       "Grace Kim", phone: "+12125550101", lat: 40.7241, lng: -73.9985,
		landmark: "Third floor, the bell is next to the flower shop", area: "SoHo",
		staff: []string{"Lena", "Aisha", "Sofia"}, opens: "10:00", closes: "20:00", days: 7, cutoffHours: 12,
		services: []demoService{
			{name: "Full body massage", description: "Warm oil, medium pressure.", minutes: 60, buffer: 15, price: 140, options: []demoOption{{"Hot stones", 15, 30}, {"30 minutes longer", 30, 60}}},
			{name: "Facial", description: "Cleanse, steam and mask.", minutes: 45, buffer: 10, price: 95},
			{name: "Manicure and pedicure", minutes: 75, buffer: 10, price: 80},
		},
	},
	{
		slug: "quillstone-dental", name: "Quillstone Dental", category: "clinic",
		description: "Check-ups, cleaning and fillings by two dentists. Bring earlier X-rays if you have them.",
		owner:       "Dr. Adam Fischer", phone: "+12125550102", lat: 40.7372, lng: -73.9846,
		landmark: "Ground floor, opposite the park gate", area: "Gramercy",
		staff: []string{"Dr. Fischer", "Dr. Osei"}, opens: "08:30", closes: "17:30", days: 6, cutoffHours: 24,
		services: []demoService{
			{name: "Dental check-up", description: "Examination and advice.", minutes: 30, buffer: 5, price: 90, sensitive: true},
			{name: "Cleaning and polishing", minutes: 45, buffer: 10, price: 150, sensitive: true, options: []demoOption{{"Fluoride treatment", 10, 40}}},
			{name: "Filling", minutes: 60, buffer: 10, price: 240, sensitive: true},
		},
	},
	{
		slug: "copperjack-barbershop", name: "Copperjack Barbershop", category: "barber",
		description: "Fades, beards and basketball talk. Open late.",
		owner:       "Marcus Reed", phone: "+12125550103", lat: 40.7196, lng: -73.9868,
		landmark: "Behind the corner deli, blue door", area: "Lower East Side",
		staff: []string{"Marcus", "Nico", "Felix"}, opens: "09:00", closes: "21:00", days: 7, cutoffHours: 3,
		services: []demoService{
			{name: "Skin fade", minutes: 40, buffer: 5, price: 45, options: []demoOption{{"Beard line-up", 10, 12}, {"Hot towel", 5, 8}}},
			{name: "Classic haircut", minutes: 30, buffer: 5, price: 35},
			{name: "Beard trim", minutes: 20, buffer: 5, price: 20},
		},
	},
	{
		slug: "larkspur-nails", name: "Larkspur Nails", category: "salon",
		description: "Gel, acrylic and henna. Walk in with a photo, leave with it on your nails.",
		owner:       "Ruth Adler", phone: "+12125550104", lat: 40.7268, lng: -73.9836,
		landmark: "Ground floor, two doors from the bookshop", area: "East Village",
		staff: []string{"Ruth", "Mina"}, opens: "10:00", closes: "19:00", days: 6, cutoffHours: 6,
		services: []demoService{
			{name: "Gel manicure", minutes: 60, buffer: 10, price: 55, options: []demoOption{{"Nail art", 20, 20}}},
			{name: "Acrylic set", minutes: 90, buffer: 10, price: 90},
			{name: "Bridal henna", description: "Hands and feet, drawn to your design.", minutes: 120, buffer: 15, price: 180},
		},
	},
	{
		slug: "tidewalk-physio", name: "Tidewalk Physical Therapy", category: "clinic",
		description: "Back pain, sports injuries and rehabilitation after surgery.",
		owner:       "Dr. Elena Marsh", phone: "+12125550105", lat: 40.7351, lng: -74.0051,
		landmark: "Beside the subway stairs, second floor", area: "West Village",
		staff: []string{"Dr. Marsh", "Andre"}, opens: "08:00", closes: "18:00", days: 6, cutoffHours: 24,
		services: []demoService{
			{name: "First assessment", minutes: 60, buffer: 10, price: 160, sensitive: true},
			{name: "Follow-up session", minutes: 45, buffer: 10, price: 110, sensitive: true},
		},
	},
	{
		slug: "owlbridge-tutoring", name: "Owlbridge Tutoring", category: "tutor",
		description: "Math, physics and English for grades 7 to 12, one to one.",
		owner:       "Oliver Grant", phone: "+12125550106", lat: 40.7862, lng: -73.9759,
		landmark: "Second floor above the stationery shop", area: "Upper West Side",
		staff: []string{"Oliver", "Fiona", "Mateo"}, opens: "14:00", closes: "20:00", days: 6, cutoffHours: 12,
		services: []demoService{
			{name: "Math lesson", minutes: 60, price: 60, options: []demoOption{{"Exam practice", 30, 25}}},
			{name: "Physics lesson", minutes: 60, price: 65},
			{name: "English conversation", minutes: 45, price: 45},
		},
	},
	{
		slug: "marigold-braids", name: "Marigold Braids & Curls", category: "salon",
		description: "Cornrows, box braids and natural hair care.",
		owner:       "Genevieve Baptiste", phone: "+12125550107", lat: 40.8098, lng: -73.9484,
		landmark: "Next to the corner pharmacy", area: "Harlem",
		staff: []string{"Genevieve", "Imani"}, opens: "09:00", closes: "19:00", days: 6, cutoffHours: 24,
		services: []demoService{
			{name: "Cornrows", description: "Straight back or to your design.", minutes: 90, buffer: 10, price: 85},
			{name: "Box braids", description: "Hair included.", minutes: 240, buffer: 15, price: 230},
			{name: "Wash and treatment", minutes: 45, buffer: 10, price: 50},
		},
	},
	{
		slug: "cedarloft-wellness", name: "Cedarloft Wellness", category: "spa",
		description: "Steam, sauna and sports massage.",
		owner:       "Theo Novak", phone: "+17185550108", lat: 40.7168, lng: -73.9584,
		landmark: "In the courtyard, first gate on the left", area: "Williamsburg",
		staff: []string{"Astrid", "Johan"}, opens: "09:00", closes: "21:00", days: 7, cutoffHours: 6,
		services: []demoService{
			{name: "Sports massage", minutes: 60, buffer: 15, price: 125},
			{name: "Steam and sauna", minutes: 60, buffer: 15, price: 55},
		},
	},
}

// Businesses whose applications wait for an admin.
var demoApplicants = []demoBusiness{
	{
		slug: "tallowmere-barbers", name: "Tallowmere Barbers", category: "barber",
		owner: "Malik Turner", phone: "+17185550109", lat: 40.6865, lng: -73.9442,
		landmark: "Across from the community garden", area: "Bedford-Stuyvesant",
		staff: []string{"Malik"}, opens: "09:00", closes: "19:00", days: 6, cutoffHours: 6,
		services: []demoService{{name: "Haircut", minutes: 30, buffer: 5, price: 35}},
	},
	{
		slug: "verbena-language-school", name: "Verbena Language School", category: "tutor",
		owner: "Lucia Moretti", phone: "+17185550110", lat: 40.7648, lng: -73.9241,
		landmark: "Above the bakery, door on the side street", area: "Astoria",
		staff: []string{"Lucia", "Paulo"}, opens: "13:00", closes: "19:00", days: 5, cutoffHours: 24,
		services: []demoService{{name: "Italian for beginners", minutes: 60, price: 60}},
	},
}

var demoCustomers = []string{
	"Emma Larsen", "Noah Patel", "Olivia Brooks", "Liam O'Connor", "Ava Rossi", "Ethan Park",
	"Isabella Cruz", "Lucas Meyer", "Amara Okafor", "Ben Goldberg", "Chloe Dubois", "Omar Haddad",
	"Hannah Weiss", "James Carter", "Yuki Tanaka", "Diego Santos", "Zoe Bennett", "Arjun Mehta",
}

// demoSlot is a time in a staff member's usual day.
type demoSlot struct {
	staff, at, service string
}

var juniperDay = []demoSlot{
	{staffHannahID, "09:00", serviceCutID}, {staffHannahID, "10:00", serviceCutID}, {staffHannahID, "11:15", serviceCutID},
	{staffHannahID, "13:30", serviceCutID}, {staffHannahID, "14:30", serviceCutID}, {staffHannahID, "15:45", serviceCutID},
	{staffDavidID, "10:00", serviceCutID}, {staffDavidID, "11:00", serviceBeardID}, {staffDavidID, "11:30", serviceCutID},
	{staffDavidID, "13:00", serviceCutID}, {staffDavidID, "14:30", serviceCutID}, {staffDavidID, "15:30", serviceBeardID},
	{staffDavidID, "16:00", serviceCutID}, {staffDavidID, "17:30", serviceCutID},
}

var foxgloveDay = []demoSlot{
	{staffSamuelID, "09:00", serviceShaveID}, {staffSamuelID, "09:40", serviceShaveID}, {staffSamuelID, "11:00", serviceShaveID},
	{staffSamuelID, "13:20", serviceShaveID}, {staffSamuelID, "15:00", serviceShaveID}, {staffSamuelID, "16:20", serviceShaveID},
	{staffSamuelID, "18:00", serviceShaveID}, {staffLeahID, "09:00", serviceColorID}, {staffLeahID, "11:00", serviceColorID},
	{staffLeahID, "14:00", serviceColorID}, {staffLeahID, "16:30", serviceColorID}, {staffLeahID, "18:30", serviceColorID},
}
