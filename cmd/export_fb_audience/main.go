package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"log"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"sale-app/config"
	"sale-app/models"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type CustomerRecord struct {
	Phones  []string
	Name    string
	Address string
	City    string
	UID     string
	Value   int64
}

var nonDigitRe = regexp.MustCompile(`\D+`)
var multiSpaceRe = regexp.MustCompile(`\s+`)

func stripDiacritics(s string) string {
	s = strings.ReplaceAll(s, "đ", "d")
	s = strings.ReplaceAll(s, "Đ", "D")
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	res, _, err := transform.String(t, s)
	if err != nil {
		return s
	}
	return res
}

// extractPhones splits a raw phone string (which might contain multiple numbers)
// and normalizes valid Vietnamese phone numbers to +84...
func extractPhones(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '/' || r == '|' || r == '\n'
	})
	var out []string
	seen := make(map[string]bool)
	for _, p := range parts {
		digits := nonDigitRe.ReplaceAllString(p, "")
		if digits == "" {
			continue
		}
		var normalized string
		switch {
		case strings.HasPrefix(digits, "84") && len(digits) >= 11 && len(digits) <= 12:
			normalized = "+" + digits
		case strings.HasPrefix(digits, "0") && len(digits) >= 10 && len(digits) <= 11:
			normalized = "+84" + digits[1:]
		case len(digits) == 9 && (digits[0] == '3' || digits[0] == '5' || digits[0] == '7' || digits[0] == '8' || digits[0] == '9'):
			normalized = "+84" + digits
		case len(digits) >= 10 && len(digits) <= 15:
			// International or other valid-length number
			normalized = "+" + digits
		default:
			continue
		}
		if !seen[normalized] {
			seen[normalized] = true
			out = append(out, normalized)
		}
	}
	return out
}

func cleanName(raw string) string {
	s := strings.TrimSpace(multiSpaceRe.ReplaceAllString(raw, " "))
	if s == "" {
		return ""
	}
	lower := strings.ToLower(stripDiacritics(s))
	// Filter out obvious placeholder/junk names
	junk := []string{"sdt", "sdt :", "sdt:", "sđt", "khach", "khach le", "unknown", "n/a", "na", "-", "."}
	for _, j := range junk {
		if lower == j {
			return ""
		}
	}
	// Strip trailing punctuation like ":"
	s = strings.TrimRight(s, ":-., ")
	return strings.TrimSpace(s)
}

// splitVietnameseName splits a full name into (firstName, lastName).
// In Vietnamese, Last Name (Họ) comes first, First Name (Tên) comes last.
func splitVietnameseName(fullName string) (fn, ln string) {
	parts := strings.Fields(fullName)
	if len(parts) == 0 {
		return "", ""
	}
	if len(parts) == 1 {
		return parts[0], ""
	}
	// Strip common honorific prefixes if followed by at least 2 name parts
	firstLower := strings.ToLower(stripDiacritics(parts[0]))
	if len(parts) >= 3 && (firstLower == "anh" || firstLower == "chi" || firstLower == "em" || firstLower == "co" || firstLower == "chu" || firstLower == "bac") {
		parts = parts[1:]
	}
	ln = parts[0]
	fn = strings.Join(parts[1:], " ")
	return fn, ln
}

type provinceRule struct {
	canonical string
	keywords  []string
}

var vnProvinces = []provinceRule{
	{"Ho Chi Minh", []string{"ho chi minh", "tp hcm", "tphcm", "tp.hcm", "tp. hcm", "sai gon", "saigon", " hcm"}},
	{"Ha Noi", []string{"ha noi", "hanoi", "hn"}},
	{"Hai Phong", []string{"hai phong", "haiphong"}},
	{"Da Nang", []string{"da nang", "danang"}},
	{"Can Tho", []string{"can tho", "cantho"}},
	{"An Giang", []string{"an giang"}},
	{"Ba Ria - Vung Tau", []string{"vung tau", "ba ria"}},
	{"Bac Giang", []string{"bac giang"}},
	{"Bac Kan", []string{"bac kan", "bac can"}},
	{"Bac Lieu", []string{"bac lieu"}},
	{"Bac Ninh", []string{"bac ninh"}},
	{"Ben Tre", []string{"ben tre"}},
	{"Binh Dinh", []string{"binh dinh", "quy nhon"}},
	{"Binh Duong", []string{"binh duong", "thu dau mot", "di an", "thuan an"}},
	{"Binh Phuoc", []string{"binh phuoc", "dong xoai"}},
	{"Binh Thuan", []string{"binh thuan", "phan thiet"}},
	{"Ca Mau", []string{"ca mau"}},
	{"Cao Bang", []string{"cao bang"}},
	{"Dak Lak", []string{"dak lak", "dac lac", "buon ma thuot"}},
	{"Dak Nong", []string{"dak nong", "dac nong"}},
	{"Dien Bien", []string{"dien bien"}},
	{"Dong Nai", []string{"dong nai", "bien hoa", "long thanh", "nhon trach"}},
	{"Dong Thap", []string{"dong thap", "cao lanh", "sa dec"}},
	{"Gia Lai", []string{"gia lai", "pleiku"}},
	{"Ha Giang", []string{"ha giang"}},
	{"Ha Nam", []string{"ha nam", "phu ly"}},
	{"Ha Tinh", []string{"ha tinh"}},
	{"Hai Duong", []string{"hai duong"}},
	{"Hau Giang", []string{"hau giang", "vi thanh"}},
	{"Hoa Binh", []string{"hoa binh"}},
	{"Hung Yen", []string{"hung yen"}},
	{"Khanh Hoa", []string{"khanh hoa", "nha trang", "cam ranh"}},
	{"Kien Giang", []string{"kien giang", "rach gia", "phu quoc"}},
	{"Kon Tum", []string{"kon tum"}},
	{"Lai Chau", []string{"lai chau"}},
	{"Lam Dong", []string{"lam dong", "da lat", "bao loc"}},
	{"Lang Son", []string{"lang son"}},
	{"Lao Cai", []string{"lao cai", "sapa"}},
	{"Long An", []string{"long an", "tan an"}},
	{"Nam Dinh", []string{"nam dinh"}},
	{"Nghe An", []string{"nghe an", "vinh"}},
	{"Ninh Binh", []string{"ninh binh"}},
	{"Ninh Thuan", []string{"ninh thuan", "phan rang"}},
	{"Phu Tho", []string{"phu tho", "viet tri"}},
	{"Phu Yen", []string{"phu yen", "tuy hoa"}},
	{"Quang Binh", []string{"quang binh", "dong hoi"}},
	{"Quang Nam", []string{"quang nam", "tam ky", "hoi an"}},
	{"Quang Ngai", []string{"quang ngai"}},
	{"Quang Ninh", []string{"quang ninh", "ha long", "cam pha", "uong bi", "mong cai"}},
	{"Quang Tri", []string{"quang tri", "dong ha"}},
	{"Soc Trang", []string{"soc trang"}},
	{"Son La", []string{"son la"}},
	{"Tay Ninh", []string{"tay ninh"}},
	{"Thai Binh", []string{"thai binh"}},
	{"Thai Nguyen", []string{"thai nguyen"}},
	{"Thanh Hoa", []string{"thanh hoa"}},
	{"Thua Thien Hue", []string{"thua thien hue", "tp hue", "hue"}},
	{"Tien Giang", []string{"tien giang", "my tho"}},
	{"Tra Vinh", []string{"tra vinh"}},
	{"Tuyen Quang", []string{"tuyen quang"}},
	{"Vinh Long", []string{"vinh long"}},
	{"Vinh Phuc", []string{"vinh phuc", "vinh yen", "tam duong"}},
	{"Yen Bai", []string{"yen bai"}},
}

func extractCity(address string) string {
	if strings.TrimSpace(address) == "" {
		return ""
	}
	normAddr := " " + strings.ToLower(stripDiacritics(address)) + " "
	for _, rule := range vnProvinces {
		for _, kw := range rule.keywords {
			if strings.Contains(normAddr, kw) {
				return rule.canonical
			}
		}
	}
	return ""
}

func strVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func main() {
	outPath := flag.String("out", "facebook_lookalike_customers.csv", "output CSV file path")
	minValue := flag.Int64("min-value", 1, "minimum customer lifetime value (VND) to include")
	flag.Parse()

	cfg := config.LoadConfig()
	db, err := gorm.Open(mysql.Open(cfg.DatabaseDSN), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		log.Fatalf("connect db: %v", err)
	}

	var consumers []models.Consumer
	if err := db.Order("id ASC").Find(&consumers).Error; err != nil {
		log.Fatalf("load consumers: %v", err)
	}
	var orders []models.Order
	if err := db.Order("id ASC").Find(&orders).Error; err != nil {
		log.Fatalf("load orders: %v", err)
	}

	// Map consumerID -> primary phone (if available)
	consumerByID := make(map[uint]models.Consumer, len(consumers))
	for _, c := range consumers {
		consumerByID[c.ID] = c
	}

	// Aggregate customers by normalized primary phone
	byPhone := make(map[string]*CustomerRecord)

	ensureCustomer := func(phones []string, name, addr, uid string) *CustomerRecord {
		if len(phones) == 0 {
			return nil
		}
		primary := phones[0]
		rec, ok := byPhone[primary]
		if !ok {
			rec = &CustomerRecord{
				Phones:  phones,
				Name:    cleanName(name),
				Address: strings.TrimSpace(addr),
				UID:     uid,
			}
			rec.City = extractCity(rec.Address)
			byPhone[primary] = rec
		} else {
			// Merge any additional phone numbers
			seen := make(map[string]bool, len(rec.Phones))
			for _, p := range rec.Phones {
				seen[p] = true
			}
			for _, p := range phones {
				if !seen[p] && len(rec.Phones) < 3 {
					rec.Phones = append(rec.Phones, p)
					seen[p] = true
				}
			}
			if rec.Name == "" {
				rec.Name = cleanName(name)
			}
			if rec.Address == "" && strings.TrimSpace(addr) != "" {
				rec.Address = strings.TrimSpace(addr)
			}
			if rec.City == "" {
				rec.City = extractCity(addr)
			}
			if rec.UID == "" && uid != "" {
				rec.UID = uid
			}
		}
		return rec
	}

	// Seed from consumers table
	for _, c := range consumers {
		phones := extractPhones(strVal(c.Phone))
		if len(phones) == 0 {
			continue
		}
		ensureCustomer(phones, strVal(c.Name), strVal(c.Address), strconv.FormatUint(uint64(c.ID), 10))
	}

	// Aggregate order values and enrich missing info
	for _, o := range orders {
		phones := extractPhones(strVal(o.Phone))
		var uid string
		var fallbackName, fallbackAddr string
		if o.ConsumerID != nil && *o.ConsumerID > 0 {
			if c, ok := consumerByID[uint(*o.ConsumerID)]; ok {
				if len(phones) == 0 {
					phones = extractPhones(strVal(c.Phone))
				}
				fallbackName = strVal(c.Name)
				fallbackAddr = strVal(c.Address)
				uid = strconv.FormatUint(uint64(c.ID), 10)
			}
		}
		if len(phones) == 0 {
			continue
		}

		name := cleanName(strVal(o.Name))
		if name == "" {
			name = cleanName(fallbackName)
		}
		addr := strings.TrimSpace(strVal(o.Address))
		if addr == "" {
			addr = strings.TrimSpace(fallbackAddr)
		}
		if uid == "" {
			uid = fmt.Sprintf("o_%d", o.ID)
		}

		rec := ensureCustomer(phones, name, addr, uid)
		if rec == nil {
			continue
		}

		var orderVal int64
		if o.FinalAmount != nil && *o.FinalAmount > 0 {
			orderVal = *o.FinalAmount
		} else if o.TotalAmount != nil && *o.TotalAmount > 0 {
			orderVal = *o.TotalAmount
		}
		rec.Value += orderVal
	}

	var list []*CustomerRecord
	var skippedZeroValue int
	for _, rec := range byPhone {
		if rec.Value < *minValue {
			skippedZeroValue++
			continue
		}
		list = append(list, rec)
	}

	// Sort by highest lifetime value first
	sort.Slice(list, func(i, j int) bool {
		if list[i].Value != list[j].Value {
			return list[i].Value > list[j].Value
		}
		return list[i].Phones[0] < list[j].Phones[0]
	})

	f, err := os.Create(*outPath)
	if err != nil {
		log.Fatalf("create output file: %v", err)
	}
	defer f.Close()

	w := csv.NewWriter(f)
	// Exact header from Facebook's example_value_based_audience_file.csv
	header := []string{
		"email", "email", "email",
		"phone", "phone", "phone",
		"madid", "fn", "ln", "zip", "ct", "st", "country",
		"dob", "doby", "gen", "age", "uid", "value",
	}
	if err := w.Write(header); err != nil {
		log.Fatalf("write header: %v", err)
	}

	var withName, withCity int
	var totalExportedValue int64
	for _, rec := range list {
		p1, p2, p3 := "", "", ""
		if len(rec.Phones) > 0 {
			p1 = rec.Phones[0]
		}
		if len(rec.Phones) > 1 {
			p2 = rec.Phones[1]
		}
		if len(rec.Phones) > 2 {
			p3 = rec.Phones[2]
		}

		fn, ln := splitVietnameseName(rec.Name)
		if fn != "" || ln != "" {
			withName++
		}
		if rec.City != "" {
			withCity++
		}
		totalExportedValue += rec.Value

		row := []string{
			"", "", "", // email, email, email
			p1, p2, p3, // phone, phone, phone
			"",                          // madid
			fn,                          // fn
			ln,                          // ln
			"",                          // zip
			rec.City,                    // ct
			"",                          // st
			"VN",                        // country
			"",                          // dob
			"",                          // doby
			"",                          // gen
			"",                          // age
			rec.UID,                     // uid
			strconv.FormatInt(rec.Value, 10), // value
		}
		if err := w.Write(row); err != nil {
			log.Fatalf("write row: %v", err)
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		log.Fatalf("flush csv: %v", err)
	}

	fmt.Printf("Exported %d unique customers to %s (skipped %d with value < %d)\n",
		len(list), *outPath, skippedZeroValue, *minValue)
	fmt.Printf("  With phone: %d (100%%)\n", len(list))
	fmt.Printf("  With name (fn/ln): %d\n", withName)
	fmt.Printf("  With city (ct): %d\n", withCity)
	fmt.Printf("  Total LTV value: %d VND\n", totalExportedValue)
}
