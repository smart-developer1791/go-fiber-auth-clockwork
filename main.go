package main

import (
	"log"
	"os"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/session"
	"github.com/gofiber/template/html/v2"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type User struct {
	ID        uint      `gorm:"primarykey"`
	Email     string    `gorm:"uniqueIndex;size:255"`
	Phone     string    `gorm:"size:20"`
	Password  string    `gorm:"size:255"`
	CreatedAt time.Time
}

type ValidationError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

type AuthResponse struct {
	Success bool              `json:"success"`
	Message string            `json:"message,omitempty"`
	Errors  []ValidationError `json:"errors,omitempty"`
	Redirect string           `json:"redirect,omitempty"`
}

var (
	db    *gorm.DB
	store *session.Store
)

func main() {
	var err error
	db, err = gorm.Open(sqlite.Open("clockwork_auth.db"), &gorm.Config{})
	if err != nil {
		log.Fatal("Failed to connect database:", err)
	}

	db.AutoMigrate(&User{})
	seedDemoUser()

	store = session.New(session.Config{
		Expiration:     24 * time.Hour,
		CookieHTTPOnly: true,
		CookieSecure:   false,
	})

	engine := html.New("./templates", ".html")
	app := fiber.New(fiber.Config{
		Views: engine,
	})

	app.Use(logger.New())

	app.Get("/", func(c *fiber.Ctx) error {
		return c.Redirect("/login")
	})

	app.Get("/login", authRedirect, func(c *fiber.Ctx) error {
		return c.Render("login", fiber.Map{})
	})

	app.Post("/api/login", handleLogin)

	app.Get("/register", authRedirect, func(c *fiber.Ctx) error {
		return c.Render("register", fiber.Map{})
	})

	app.Post("/api/register", handleRegister)

	app.Get("/dashboard", requireAuth, func(c *fiber.Ctx) error {
		sess, _ := store.Get(c)
		return c.Render("dashboard", fiber.Map{
			"email": sess.Get("email"),
		})
	})

	app.Post("/logout", func(c *fiber.Ctx) error {
		sess, _ := store.Get(c)
		sess.Destroy()
		return c.Redirect("/login")
	})

	app.Post("/api/validate-field", handleFieldValidation)

	port := os.Getenv("PORT")
	if port == "" {
		port = "3000"
	}

	log.Printf("⚙️ Clockwork Authentication running on port %s", port)
	log.Fatal(app.Listen(":" + port))
}

func seedDemoUser() {
	var count int64
	db.Model(&User{}).Count(&count)
	if count == 0 {
		hashedPassword, _ := bcrypt.GenerateFromPassword([]byte("clockwork2024"), bcrypt.DefaultCost)
		demoUser := User{
			Email:    "demo@clockwork.io",
			Phone:    "+1 (555) 867-5309",
			Password: string(hashedPassword),
		}
		db.Create(&demoUser)
		log.Println("⚙️ Demo user created: demo@clockwork.io / clockwork2024")
	}
}

func authRedirect(c *fiber.Ctx) error {
	sess, _ := store.Get(c)
	if sess.Get("userID") != nil {
		return c.Redirect("/dashboard")
	}
	return c.Next()
}

func requireAuth(c *fiber.Ctx) error {
	sess, _ := store.Get(c)
	if sess.Get("userID") == nil {
		return c.Redirect("/login")
	}
	return c.Next()
}

func handleLogin(c *fiber.Ctx) error {
	email := strings.TrimSpace(c.FormValue("email"))
	password := c.FormValue("password")

	var errors []ValidationError

	if email == "" {
		errors = append(errors, ValidationError{Field: "email", Message: "Email is required"})
	} else if !isValidEmail(email) {
		errors = append(errors, ValidationError{Field: "email", Message: "Invalid email format"})
	}

	if password == "" {
		errors = append(errors, ValidationError{Field: "password", Message: "Password is required"})
	}

	if len(errors) > 0 {
		return c.Status(400).JSON(AuthResponse{Success: false, Errors: errors})
	}

	var user User
	result := db.Where("email = ?", strings.ToLower(email)).First(&user)
	if result.Error != nil {
		return c.Status(401).JSON(AuthResponse{
			Success: false,
			Errors:  []ValidationError{{Field: "email", Message: "No account found with this email"}},
		})
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(password)); err != nil {
		return c.Status(401).JSON(AuthResponse{
			Success: false,
			Errors:  []ValidationError{{Field: "password", Message: "Incorrect password"}},
		})
	}

	sess, _ := store.Get(c)
	sess.Set("userID", user.ID)
	sess.Set("email", user.Email)
	sess.Save()

	return c.JSON(AuthResponse{Success: true, Redirect: "/dashboard"})
}

func handleRegister(c *fiber.Ctx) error {
	email := strings.TrimSpace(strings.ToLower(c.FormValue("email")))
	password := c.FormValue("password")
	confirmPassword := c.FormValue("confirm_password")

	var errors []ValidationError

	if email == "" {
		errors = append(errors, ValidationError{Field: "email", Message: "Email is required"})
	} else if !isValidEmail(email) {
		errors = append(errors, ValidationError{Field: "email", Message: "Invalid email format"})
	} else {
		var existing User
		if db.Where("email = ?", email).First(&existing).Error == nil {
			errors = append(errors, ValidationError{Field: "email", Message: "This email is already registered"})
		}
	}

	if password == "" {
		errors = append(errors, ValidationError{Field: "password", Message: "Password is required"})
	} else {
		if len(password) < 8 {
			errors = append(errors, ValidationError{Field: "password", Message: "Password must be at least 8 characters"})
		}
		if !containsUpper(password) {
			errors = append(errors, ValidationError{Field: "password", Message: "Password must contain uppercase letter"})
		}
		if !containsLower(password) {
			errors = append(errors, ValidationError{Field: "password", Message: "Password must contain lowercase letter"})
		}
		if !containsDigit(password) {
			errors = append(errors, ValidationError{Field: "password", Message: "Password must contain a number"})
		}
	}

	if confirmPassword == "" {
		errors = append(errors, ValidationError{Field: "confirm_password", Message: "Please confirm your password"})
	} else if password != confirmPassword {
		errors = append(errors, ValidationError{Field: "confirm_password", Message: "Passwords do not match"})
	}

	if len(errors) > 0 {
		return c.Status(400).JSON(AuthResponse{Success: false, Errors: errors})
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return c.Status(500).JSON(AuthResponse{Success: false, Message: "Server error"})
	}

	user := User{
		Email:    email,
		Password: string(hashedPassword),
	}

	if result := db.Create(&user); result.Error != nil {
		return c.Status(500).JSON(AuthResponse{Success: false, Message: "Failed to create account"})
	}

	sess, _ := store.Get(c)
	sess.Set("userID", user.ID)
	sess.Set("email", user.Email)
	sess.Save()

	return c.JSON(AuthResponse{Success: true, Redirect: "/dashboard"})
}

func handleFieldValidation(c *fiber.Ctx) error {
	field := c.FormValue("field")
	value := strings.TrimSpace(c.FormValue("value"))

	switch field {
	case "email":
		if value == "" {
			return c.JSON(fiber.Map{"valid": false, "message": "Email is required"})
		}
		if !isValidEmail(value) {
			return c.JSON(fiber.Map{"valid": false, "message": "Invalid email format"})
		}
		var existing User
		if db.Where("email = ?", strings.ToLower(value)).First(&existing).Error == nil {
			return c.JSON(fiber.Map{"valid": false, "message": "Email already registered"})
		}
		return c.JSON(fiber.Map{"valid": true, "message": "Email available"})

	case "password":
		if value == "" {
			return c.JSON(fiber.Map{"valid": false, "message": "Password is required", "strength": 0})
		}
		strength := calculatePasswordStrength(value)
		if strength < 4 {
			tips := getPasswordTips(value)
			return c.JSON(fiber.Map{"valid": false, "message": tips, "strength": strength})
		}
		return c.JSON(fiber.Map{"valid": true, "message": "Strong password", "strength": strength})

	case "confirm_password":
		password := c.FormValue("password")
		if value == "" {
			return c.JSON(fiber.Map{"valid": false, "message": "Please confirm password"})
		}
		if value != password {
			return c.JSON(fiber.Map{"valid": false, "message": "Passwords do not match"})
		}
		return c.JSON(fiber.Map{"valid": true, "message": "Passwords match"})
	}

	return c.JSON(fiber.Map{"valid": true})
}

func isValidEmail(email string) bool {
	if len(email) < 5 || len(email) > 254 {
		return false
	}
	atIndex := strings.Index(email, "@")
	if atIndex < 1 {
		return false
	}
	dotIndex := strings.LastIndex(email, ".")
	if dotIndex < atIndex+2 || dotIndex >= len(email)-1 {
		return false
	}
	return true
}

func containsUpper(s string) bool {
	for _, r := range s {
		if r >= 'A' && r <= 'Z' {
			return true
		}
	}
	return false
}

func containsLower(s string) bool {
	for _, r := range s {
		if r >= 'a' && r <= 'z' {
			return true
		}
	}
	return false
}

func containsDigit(s string) bool {
	for _, r := range s {
		if r >= '0' && r <= '9' {
			return true
		}
	}
	return false
}

func containsSpecial(s string) bool {
	special := "!@#$%^&*()_+-=[]{}|;:,.<>?"
	for _, r := range s {
		if strings.ContainsRune(special, r) {
			return true
		}
	}
	return false
}

func calculatePasswordStrength(password string) int {
	strength := 0
	if len(password) >= 8 {
		strength++
	}
	if containsLower(password) {
		strength++
	}
	if containsUpper(password) {
		strength++
	}
	if containsDigit(password) {
		strength++
	}
	if containsSpecial(password) {
		strength++
	}
	return strength
}

func getPasswordTips(password string) string {
	var tips []string
	if len(password) < 8 {
		tips = append(tips, "8+ chars")
	}
	if !containsUpper(password) {
		tips = append(tips, "uppercase")
	}
	if !containsLower(password) {
		tips = append(tips, "lowercase")
	}
	if !containsDigit(password) {
		tips = append(tips, "number")
	}
	if len(tips) == 0 {
		return "Add special character for extra security"
	}
	return "Need: " + strings.Join(tips, ", ")
}
