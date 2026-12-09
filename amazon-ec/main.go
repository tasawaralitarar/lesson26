package main

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/term"
	_ "modernc.org/sqlite"
)

const maxProductImages = 8 // 画像上限8枚を維持

type Product struct {
	ID          int      `json:"id"`
	Name        string   `json:"name"`
	Price       int      `json:"price"`
	Image       string   `json:"image"`
	Images      []string `json:"images"`
	Stock       int      `json:"stock"`
	Description string   `json:"description"`
	Category    string   `json:"category"`
	AvgRating   float64  `json:"avg_rating"`
	ReviewCount int      `json:"review_count"`
}

type AdminProduct struct {
	ID            int      `json:"id"`
	Name          string   `json:"name"`
	Price         int      `json:"price"`
	Stock         int      `json:"stock"`
	Image         string   `json:"image"`
	ImageFilename string   `json:"image_filename"`
	Images        []string `json:"images"`
	ImageFiles    []string `json:"image_filenames"`
	IsActive      int      `json:"is_active"`
	Description   string   `json:"description"`
	Category      string   `json:"category"`
}

type ProductInput struct {
	Name           *string   `json:"name"`
	Price          *int      `json:"price"`
	Stock          *int      `json:"stock"`
	ImageFilename  *string   `json:"image_filename"`
	ImageFilenames *[]string `json:"image_filenames"`
	Description    *string   `json:"description"`
	Category       *string   `json:"category"`
}

const (
	uploadDir     = "./static/uploads"
	maxUploadSize = 5 << 20
)

var imageNameRe = regexp.MustCompile(`^[0-9a-f]{32}\.(jpg|png|webp)$`)

type OrderRequest struct {
	ProductID int `json:"product_id"`
	Quantity  int `json:"quantity"`
	AddressID int `json:"address_id"`
}

type BatchOrderRequest struct {
	Items     []OrderRequest `json:"items"`
	AddressID int            `json:"address_id"`
}

type OrderResponse struct {
	ID                 int    `json:"id"`
	OrderGroupID       string `json:"order_group_id"`
	ProductID          int    `json:"product_id"`
	ProductName        string `json:"product_name"`
	Price              int    `json:"price"`
	Quantity           int    `json:"quantity"`
	PaidAmount         int    `json:"paid_amount"`
	CouponCode         string `json:"coupon_code"`
	CreatedAt          string `json:"created_at"`
	ShippingStatus     string `json:"shipping_status"`
	PaymentStatus      string `json:"payment_status"`
	Carrier            string `json:"carrier"`
	TrackingNumber     string `json:"tracking_number"`
	ShippingAddress    string `json:"shipping_address"`
	ExchangeTargetID   int    `json:"exchange_target_id"`
	ExchangeTargetName string `json:"exchange_target_name"`
	ExchangeStatus     string `json:"exchange_status"`
}

type PaymentRequest struct {
	OrderIDs   []int  `json:"order_ids"`
	Method     string `json:"method"`
	CouponCode string `json:"coupon_code"`
}

var db *sql.DB

func main() {
	mime.AddExtensionType(".css", "text/css; charset=utf-8")
	mime.AddExtensionType(".js", "text/javascript; charset=utf-8")

	var err error
	db, err = sql.Open("sqlite", "./ec.db")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	initDB()

	if len(os.Args) >= 2 && os.Args[1] == "--set-admin" {
		if len(os.Args) != 3 {
			log.Fatal("使い方: go run main.go --set-admin 管理者ID")
		}
		if err := setAdmin(os.Args[2]); err != nil {
			log.Fatal("管理者設定失敗: ", err)
		}
		fmt.Println("管理者アカウントを設定しました:", strings.TrimSpace(os.Args[2]))
		return
	}

	if err := os.MkdirAll(uploadDir, 0755); err != nil {
		log.Fatal("アップロード用フォルダ作成失敗: ", err)
	}

	// 既存・第25回前半API
	http.HandleFunc("/api/products", getProductsHandler)
	http.HandleFunc("/api/product", getProductDetailHandler)
	http.HandleFunc("/api/orders", ordersHandler)
	http.HandleFunc("/api/orders/batch", createBatchOrderHandler)
	http.HandleFunc("/api/payments", createPaymentHandler)
	http.HandleFunc("/api/register", registerHandler)
	http.HandleFunc("/api/login", loginHandler)
	http.HandleFunc("/api/me", meHandler)
	http.HandleFunc("/api/logout", logoutHandler)
	http.HandleFunc("/api/wishlist", wishlistHandler)

	// 第25回後半追加API（11〜20）
	http.HandleFunc("/api/reviews", reviewsHandler)
	http.HandleFunc("/api/related", relatedProductsHandler)
	http.HandleFunc("/api/cart", cartHandler)
	http.HandleFunc("/api/cart/merge", cartMergeHandler)
	http.HandleFunc("/api/addresses", addressesHandler)
	http.HandleFunc("/api/notifications", notificationsHandler)
	http.HandleFunc("/api/notifications/read", notificationsReadHandler)
	http.HandleFunc("/api/coupons/validate", validateCouponHandler)
	http.HandleFunc("/api/orders/exchange", requestExchangeHandler)

	// 管理者API
	http.HandleFunc("/api/admin/products", adminProductsHandler)
	http.HandleFunc("/api/admin/product", adminProductHandler)
	http.HandleFunc("/api/admin/upload", adminUploadHandler)
	http.HandleFunc("/api/admin/shipments", adminShipmentsHandler)
	http.HandleFunc("/api/admin/shipments/dispatch", adminDispatchHandler)
	http.HandleFunc("/api/admin/shipments/deliver", adminDeliverHandler)
	http.HandleFunc("/api/orders/cancel", cancelOrderHandler)
	http.HandleFunc("/api/orders/return", returnOrderHandler)
	http.HandleFunc("/api/admin/returns/approve", adminReturnApproveHandler)
	http.HandleFunc("/api/admin/returns/reject", adminReturnRejectHandler)
	http.HandleFunc("/api/admin/returns/refund-fail", adminRefundFailHandler)
	http.HandleFunc("/api/admin/exchanges/approve", adminExchangeApproveHandler)
	http.HandleFunc("/api/admin/exchanges/reject", adminExchangeRejectHandler)

	fs := http.FileServer(http.Dir("./static"))
	http.Handle("/", noCache(fs))

	port := ":8080"
	fmt.Printf("Server starting on http://localhost%s ...\n", port)
	if err := http.ListenAndServe(port, nil); err != nil {
		log.Fatal(err)
	}
}

func initDB() {
	for _, query := range []string{
		`CREATE TABLE IF NOT EXISTS products (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, price INTEGER NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS orders (id INTEGER PRIMARY KEY AUTOINCREMENT, product_id INTEGER NOT NULL, quantity INTEGER NOT NULL, created_at DATETIME DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE IF NOT EXISTS payments (id INTEGER PRIMARY KEY AUTOINCREMENT, order_id INTEGER NOT NULL, amount INTEGER NOT NULL, method TEXT NOT NULL, status TEXT NOT NULL, created_at DATETIME DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE IF NOT EXISTS users (id INTEGER PRIMARY KEY AUTOINCREMENT, username TEXT UNIQUE NOT NULL, password_hash TEXT NOT NULL, created_at DATETIME DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE IF NOT EXISTS sessions (token TEXT PRIMARY KEY, user_id INTEGER NOT NULL, created_at DATETIME DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE IF NOT EXISTS wishlists (user_id INTEGER NOT NULL, product_id INTEGER NOT NULL, created_at DATETIME DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY (user_id, product_id))`,
		`CREATE TABLE IF NOT EXISTS product_images (id INTEGER PRIMARY KEY AUTOINCREMENT, product_id INTEGER NOT NULL, filename TEXT NOT NULL, sort_order INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE IF NOT EXISTS reviews (id INTEGER PRIMARY KEY AUTOINCREMENT, product_id INTEGER NOT NULL, user_id INTEGER NOT NULL, rating INTEGER NOT NULL, comment TEXT NOT NULL DEFAULT '', updated_at DATETIME DEFAULT CURRENT_TIMESTAMP, UNIQUE(product_id, user_id))`,
		`CREATE TABLE IF NOT EXISTS cart_items (user_id INTEGER NOT NULL, product_id INTEGER NOT NULL, quantity INTEGER NOT NULL, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY (user_id, product_id))`,
		`CREATE TABLE IF NOT EXISTS addresses (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, label TEXT NOT NULL, recipient TEXT NOT NULL, postal_code TEXT NOT NULL, address_line TEXT NOT NULL, phone TEXT NOT NULL DEFAULT '', created_at DATETIME DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE IF NOT EXISTS notifications (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, title TEXT NOT NULL, body TEXT NOT NULL, is_read INTEGER NOT NULL DEFAULT 0, created_at DATETIME DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE IF NOT EXISTS coupons (code TEXT PRIMARY KEY, discount_type TEXT NOT NULL, discount_value INTEGER NOT NULL, min_amount INTEGER NOT NULL DEFAULT 0, expires_at TEXT NOT NULL, is_active INTEGER NOT NULL DEFAULT 1)`,
		`CREATE TABLE IF NOT EXISTS coupon_usages (user_id INTEGER NOT NULL, coupon_code TEXT NOT NULL, order_group_id TEXT NOT NULL, used_at DATETIME DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY (user_id, coupon_code))`,
	} {
		if _, err := db.Exec(query); err != nil {
			log.Fatal("テーブル作成失敗: ", err)
		}
	}

	var columnCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('payments') WHERE name = 'order_id'").Scan(&columnCount); err != nil || columnCount != 1 {
		log.Fatal("paymentsテーブルにorder_idがありません")
	}

	for _, m := range []struct{ table, column, def string }{
		{"orders", "user_id", "INTEGER"},
		{"orders", "shipping_status", "TEXT NOT NULL DEFAULT '受付'"},
		{"orders", "order_group_id", "TEXT NOT NULL DEFAULT ''"},
		{"orders", "carrier", "TEXT NOT NULL DEFAULT ''"},
		{"orders", "tracking_number", "TEXT NOT NULL DEFAULT ''"},
		{"orders", "shipping_address", "TEXT NOT NULL DEFAULT ''"},
		{"orders", "exchange_target_id", "INTEGER NOT NULL DEFAULT 0"},
		{"orders", "exchange_status", "TEXT NOT NULL DEFAULT ''"},
		{"payments", "coupon_code", "TEXT NOT NULL DEFAULT ''"},
		{"payments", "discount_amount", "INTEGER NOT NULL DEFAULT 0"},
		{"products", "stock", "INTEGER NOT NULL DEFAULT 0"},
		{"products", "image_filename", "TEXT"},
		{"products", "is_active", "INTEGER NOT NULL DEFAULT 1"},
		{"products", "description", "TEXT NOT NULL DEFAULT ''"},
		{"products", "category", "TEXT NOT NULL DEFAULT ''"},
		{"users", "is_admin", "INTEGER NOT NULL DEFAULT 0"},
	} {
		addColumnIfMissing(m.table, m.column, m.def)
	}

	_, _ = db.Exec(`UPDATE orders SET order_group_id = 'ORD-' || printf('%06d', id) WHERE order_group_id = ''`)
	_, _ = db.Exec(`INSERT INTO product_images (product_id, filename, sort_order)
		SELECT id, image_filename, 0 FROM products
		WHERE image_filename IS NOT NULL AND image_filename != ''
		AND id NOT IN (SELECT DISTINCT product_id FROM product_images)`)

	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM products").Scan(&count); err == nil && count == 0 {
		_, _ = db.Exec(`INSERT INTO products (name, price, stock, category, description) VALUES 
			('ノートパソコン', 120000, 10, 'パソコン・周辺機器', '高性能で持ち運びに便利なノートパソコンです。'),
			('ワイヤレスマウス', 3500, 25, 'パソコン・周辺機器', '静音設計のワイヤレスマウスです。'),
			('USBメモリ 64GB', 1200, 3, 'ストレージ', '高速データ転送に対応した64GB USBメモリです。');`)
	}

	// サンプルクーポン登録（未登録時のみ）
	_, _ = db.Exec(`INSERT OR IGNORE INTO coupons (code, discount_type, discount_value, min_amount, expires_at, is_active) VALUES
		('WELCOME10', 'percent', 10, 1000, '2099-12-31', 1),
		('SAVE500', 'fixed', 500, 2000, '2099-12-31', 1),
		('EXPIRED10', 'percent', 10, 0, '2020-01-01', 1)`)
}

func addNotification(tx *sql.Tx, userID int64, title, body string) {
	if userID <= 0 {
		return
	}
	if tx != nil {
		_, _ = tx.Exec("INSERT INTO notifications (user_id, title, body) VALUES (?, ?, ?)", userID, title, body)
	} else {
		_, _ = db.Exec("INSERT INTO notifications (user_id, title, body) VALUES (?, ?, ?)", userID, title, body)
	}
}

func fetchProductImageFilenames(productID int) []string {
	rows, err := db.Query("SELECT filename FROM product_images WHERE product_id = ? ORDER BY sort_order, id", productID)
	if err != nil {
		return []string{}
	}
	defer rows.Close()
	files := []string{}
	for rows.Next() {
		var fn string
		if err := rows.Scan(&fn); err == nil && imageNameRe.MatchString(fn) {
			files = append(files, fn)
		}
	}
	return files
}

func filenamesToURLs(files []string) []string {
	urls := make([]string, 0, len(files))
	for _, fn := range files {
		if imageNameRe.MatchString(fn) {
			urls = append(urls, "/uploads/"+fn)
		}
	}
	return urls
}

func enrichProduct(p *Product, img sql.NullString) {
	p.Image = imageURL(img)
	files := fetchProductImageFilenames(p.ID)
	p.Images = filenamesToURLs(files)
	if len(p.Images) > 0 {
		p.Image = p.Images[0]
	} else if p.Image != "" {
		p.Images = []string{p.Image}
	} else {
		p.Images = []string{}
	}
	_ = db.QueryRow("SELECT COALESCE(AVG(rating), 0), COUNT(*) FROM reviews WHERE product_id = ?", p.ID).Scan(&p.AvgRating, &p.ReviewCount)
}

func getProductsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rows, err := db.Query("SELECT id, name, price, stock, image_filename, description, category FROM products WHERE is_active = 1 ORDER BY id")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	products := []Product{}
	imgs := []sql.NullString{}
	for rows.Next() {
		var p Product
		var img sql.NullString
		if err := rows.Scan(&p.ID, &p.Name, &p.Price, &p.Stock, &img, &p.Description, &p.Category); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		products = append(products, p)
		imgs = append(imgs, img)
	}
	for i := range products {
		enrichProduct(&products[i], imgs[i])
	}
	writeJSON(w, http.StatusOK, products)
}

func getProductDetailHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id, err := strconv.Atoi(r.URL.Query().Get("id"))
	if err != nil || id <= 0 {
		http.Error(w, "Invalid id parameter", http.StatusBadRequest)
		return
	}

	var p Product
	var img sql.NullString
	err = db.QueryRow("SELECT id, name, price, stock, image_filename, description, category FROM products WHERE id = ? AND is_active = 1", id).
		Scan(&p.ID, &p.Name, &p.Price, &p.Stock, &img, &p.Description, &p.Category)
	if err != nil {
		if err == sql.ErrNoRows {
			http.Error(w, "Product not found", http.StatusNotFound)
		} else {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
		return
	}
	enrichProduct(&p, img)
	writeJSON(w, http.StatusOK, p)
}

// ===== 12. 関連商品のおすすめ（同じカテゴリの公開商品を最大4件） =====
func relatedProductsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id, err := strconv.Atoi(r.URL.Query().Get("id"))
	if err != nil || id <= 0 {
		http.Error(w, "Invalid id", http.StatusBadRequest)
		return
	}
	var category string
	if err := db.QueryRow("SELECT category FROM products WHERE id = ?", id).Scan(&category); err != nil {
		writeJSON(w, http.StatusOK, []Product{})
		return
	}
	if strings.TrimSpace(category) == "" {
		writeJSON(w, http.StatusOK, []Product{})
		return
	}
	rows, err := db.Query("SELECT id, name, price, stock, image_filename, description, category FROM products WHERE is_active = 1 AND category = ? AND id != ? ORDER BY id LIMIT 4", category, id)
	if err != nil {
		http.Error(w, "関連商品取得失敗", http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	list := []Product{}
	imgs := []sql.NullString{}
	for rows.Next() {
		var p Product
		var img sql.NullString
		if err := rows.Scan(&p.ID, &p.Name, &p.Price, &p.Stock, &img, &p.Description, &p.Category); err == nil {
			list = append(list, p)
			imgs = append(imgs, img)
		}
	}
	for i := range list {
		enrichProduct(&list[i], imgs[i])
	}
	writeJSON(w, http.StatusOK, list)
}

// ===== 11. 購入者レビュー・星評価 =====
func reviewsHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		pid, err := strconv.Atoi(r.URL.Query().Get("product_id"))
		if err != nil || pid <= 0 {
			http.Error(w, "Invalid product_id", http.StatusBadRequest)
			return
		}
		userID, loggedIn := currentUserID(r)
		canReview := false
		if loggedIn {
			var purchased int
			_ = db.QueryRow(`SELECT COUNT(*) FROM orders o JOIN payments p ON p.order_id = o.id
				WHERE o.user_id = ? AND o.product_id = ? AND p.status = 'paid'`, userID, pid).Scan(&purchased)
			canReview = purchased > 0
		}

		rows, err := db.Query(`SELECT r.id, r.user_id, u.username, r.rating, r.comment, r.updated_at
			FROM reviews r JOIN users u ON u.id = r.user_id WHERE r.product_id = ? ORDER BY r.updated_at DESC`, pid)
		if err != nil {
			http.Error(w, "レビュー取得失敗", http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		type ReviewItem struct {
			ID        int    `json:"id"`
			Username  string `json:"username"`
			Rating    int    `json:"rating"`
			Comment   string `json:"comment"`
			UpdatedAt string `json:"updated_at"`
			IsMine    bool   `json:"is_mine"`
		}
		items := []ReviewItem{}
		var sum int
		for rows.Next() {
			var it ReviewItem
			var uid int64
			if err := rows.Scan(&it.ID, &uid, &it.Username, &it.Rating, &it.Comment, &it.UpdatedAt); err == nil {
				it.IsMine = loggedIn && uid == userID
				sum += it.Rating
				items = append(items, it)
			}
		}
		avg := 0.0
		if len(items) > 0 {
			avg = float64(sum) / float64(len(items))
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"avg_rating": avg,
			"count":      len(items),
			"can_review": canReview,
			"reviews":    items,
		})

	case http.MethodPost:
		userID, ok := currentUserID(r)
		if !ok {
			http.Error(w, "ログインが必要です", http.StatusUnauthorized)
			return
		}
		if !sameOrigin(w, r) {
			return
		}
		var req struct {
			ProductID int    `json:"product_id"`
			Rating    int    `json:"rating"`
			Comment   string `json:"comment"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid JSON", http.StatusBadRequest)
			return
		}
		if req.ProductID <= 0 || req.Rating < 1 || req.Rating > 5 {
			http.Error(w, "星評価は1〜5で指定してください", http.StatusBadRequest)
			return
		}
		comment := strings.TrimSpace(req.Comment)
		if utf8.RuneCountInString(comment) > 500 {
			http.Error(w, "コメントは500文字以内で入力してください", http.StatusBadRequest)
			return
		}
		var purchased int
		if err := db.QueryRow(`SELECT COUNT(*) FROM orders o JOIN payments p ON p.order_id = o.id
			WHERE o.user_id = ? AND o.product_id = ? AND p.status = 'paid'`, userID, req.ProductID).Scan(&purchased); err != nil || purchased == 0 {
			http.Error(w, "この商品を決済済みの購入者のみレビューを投稿できます", http.StatusForbidden)
			return
		}
		_, err := db.Exec(`INSERT INTO reviews (product_id, user_id, rating, comment, updated_at)
			VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP)
			ON CONFLICT(product_id, user_id) DO UPDATE SET rating = excluded.rating, comment = excluded.comment, updated_at = CURRENT_TIMESTAMP`,
			req.ProductID, userID, req.Rating, comment)
		if err != nil {
			http.Error(w, "レビュー保存失敗", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"message": "レビューを保存しました"})

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// ===== 13. アカウントごとのカート保存（SQLite） =====
func cartHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return
	}

	switch r.Method {
	case http.MethodGet:
		rows, err := db.Query(`SELECT c.product_id, p.name, p.price, c.quantity, p.stock
			FROM cart_items c JOIN products p ON p.id = c.product_id
			WHERE c.user_id = ? AND p.is_active = 1 ORDER BY c.updated_at DESC`, userID)
		if err != nil {
			http.Error(w, "カート取得失敗", http.StatusInternalServerError)
			return
		}
		defer rows.Close()
		type CartItem struct {
			ID       int    `json:"id"`
			Name     string `json:"name"`
			Price    int    `json:"price"`
			Quantity int    `json:"quantity"`
			Stock    int    `json:"stock"`
		}
		items := []CartItem{}
		for rows.Next() {
			var it CartItem
			if err := rows.Scan(&it.ID, &it.Name, &it.Price, &it.Quantity, &it.Stock); err == nil {
				items = append(items, it)
			}
		}
		writeJSON(w, http.StatusOK, items)

	case http.MethodPost:
		if !sameOrigin(w, r) {
			return
		}
		var req struct {
			ProductID int  `json:"product_id"`
			Quantity  int  `json:"quantity"`
			SetExact  bool `json:"set_exact"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ProductID <= 0 {
			http.Error(w, "Invalid input", http.StatusBadRequest)
			return
		}
		if req.Quantity <= 0 {
			_, _ = db.Exec("DELETE FROM cart_items WHERE user_id = ? AND product_id = ?", userID, req.ProductID)
			writeJSON(w, http.StatusOK, map[string]string{"message": "カートから削除しました"})
			return
		}
		var active int
		if err := db.QueryRow("SELECT COUNT(*) FROM products WHERE id = ? AND is_active = 1", req.ProductID).Scan(&active); err != nil || active == 0 {
			http.Error(w, "商品が見つかりません", http.StatusNotFound)
			return
		}
		if req.SetExact {
			_, err := db.Exec(`INSERT INTO cart_items (user_id, product_id, quantity, updated_at) VALUES (?, ?, ?, CURRENT_TIMESTAMP)
				ON CONFLICT(user_id, product_id) DO UPDATE SET quantity = excluded.quantity, updated_at = CURRENT_TIMESTAMP`,
				userID, req.ProductID, req.Quantity)
			if err != nil {
				http.Error(w, "カート更新失敗", http.StatusInternalServerError)
				return
			}
		} else {
			_, err := db.Exec(`INSERT INTO cart_items (user_id, product_id, quantity, updated_at) VALUES (?, ?, ?, CURRENT_TIMESTAMP)
				ON CONFLICT(user_id, product_id) DO UPDATE SET quantity = cart_items.quantity + excluded.quantity, updated_at = CURRENT_TIMESTAMP`,
				userID, req.ProductID, req.Quantity)
			if err != nil {
				http.Error(w, "カート追加失敗", http.StatusInternalServerError)
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]string{"message": "カートを更新しました"})

	case http.MethodDelete:
		if !sameOrigin(w, r) {
			return
		}
		pidStr := r.URL.Query().Get("product_id")
		if pidStr == "" {
			_, _ = db.Exec("DELETE FROM cart_items WHERE user_id = ?", userID)
		} else {
			pid, err := strconv.Atoi(pidStr)
			if err != nil || pid <= 0 {
				http.Error(w, "Invalid product_id", http.StatusBadRequest)
				return
			}
			_, _ = db.Exec("DELETE FROM cart_items WHERE user_id = ? AND product_id = ?", userID, pid)
		}
		writeJSON(w, http.StatusOK, map[string]string{"message": "カートから削除しました"})

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// 既存ブラウザーカートの引き継ぎ（数量を加算して統合）
func cartMergeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	userID, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return
	}
	if !sameOrigin(w, r) {
		return
	}
	var req struct {
		Items []struct {
			ID       int `json:"id"`
			Quantity int `json:"quantity"`
		} `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}
	for _, it := range req.Items {
		if it.ID <= 0 || it.Quantity <= 0 {
			continue
		}
		var active int
		if err := db.QueryRow("SELECT COUNT(*) FROM products WHERE id = ? AND is_active = 1", it.ID).Scan(&active); err == nil && active > 0 {
			_, _ = db.Exec(`INSERT INTO cart_items (user_id, product_id, quantity, updated_at) VALUES (?, ?, ?, CURRENT_TIMESTAMP)
				ON CONFLICT(user_id, product_id) DO UPDATE SET quantity = cart_items.quantity + excluded.quantity, updated_at = CURRENT_TIMESTAMP`,
				userID, it.ID, it.Quantity)
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "カートを統合しました"})
}

// ===== 15. 住所録・注文時の配送先指定 =====
func addressesHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return
	}

	switch r.Method {
	case http.MethodGet:
		rows, err := db.Query("SELECT id, label, recipient, postal_code, address_line, phone FROM addresses WHERE user_id = ? ORDER BY id DESC", userID)
		if err != nil {
			http.Error(w, "住所録取得失敗", http.StatusInternalServerError)
			return
		}
		defer rows.Close()
		type AddressItem struct {
			ID          int    `json:"id"`
			Label       string `json:"label"`
			Recipient   string `json:"recipient"`
			PostalCode  string `json:"postal_code"`
			AddressLine string `json:"address_line"`
			Phone       string `json:"phone"`
		}
		list := []AddressItem{}
		for rows.Next() {
			var a AddressItem
			if err := rows.Scan(&a.ID, &a.Label, &a.Recipient, &a.PostalCode, &a.AddressLine, &a.Phone); err == nil {
				list = append(list, a)
			}
		}
		writeJSON(w, http.StatusOK, list)

	case http.MethodPost:
		if !sameOrigin(w, r) {
			return
		}
		var req struct {
			Label       string `json:"label"`
			Recipient   string `json:"recipient"`
			PostalCode  string `json:"postal_code"`
			AddressLine string `json:"address_line"`
			Phone       string `json:"phone"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid JSON", http.StatusBadRequest)
			return
		}
		req.Label = strings.TrimSpace(req.Label)
		req.Recipient = strings.TrimSpace(req.Recipient)
		req.PostalCode = strings.TrimSpace(req.PostalCode)
		req.AddressLine = strings.TrimSpace(req.AddressLine)
		req.Phone = strings.TrimSpace(req.Phone)
		if req.Recipient == "" || req.PostalCode == "" || req.AddressLine == "" {
			http.Error(w, "受取人・郵便番号・住所は必須です", http.StatusBadRequest)
			return
		}
		if req.Label == "" {
			req.Label = "自宅"
		}
		res, err := db.Exec("INSERT INTO addresses (user_id, label, recipient, postal_code, address_line, phone) VALUES (?, ?, ?, ?, ?, ?)",
			userID, req.Label, req.Recipient, req.PostalCode, req.AddressLine, req.Phone)
		if err != nil {
			http.Error(w, "住所登録失敗", http.StatusInternalServerError)
			return
		}
		id, _ := res.LastInsertId()
		writeJSON(w, http.StatusCreated, map[string]interface{}{"id": id, "message": "住所を登録しました"})

	case http.MethodPut:
		if !sameOrigin(w, r) {
			return
		}
		id, err := strconv.Atoi(r.URL.Query().Get("id"))
		if err != nil || id <= 0 {
			http.Error(w, "Invalid id", http.StatusBadRequest)
			return
		}
		var req struct {
			Label       string `json:"label"`
			Recipient   string `json:"recipient"`
			PostalCode  string `json:"postal_code"`
			AddressLine string `json:"address_line"`
			Phone       string `json:"phone"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid JSON", http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.Recipient) == "" || strings.TrimSpace(req.PostalCode) == "" || strings.TrimSpace(req.AddressLine) == "" {
			http.Error(w, "受取人・郵便番号・住所は必須です", http.StatusBadRequest)
			return
		}
		_, err = db.Exec("UPDATE addresses SET label=?, recipient=?, postal_code=?, address_line=?, phone=? WHERE id=? AND user_id=?",
			strings.TrimSpace(req.Label), strings.TrimSpace(req.Recipient), strings.TrimSpace(req.PostalCode), strings.TrimSpace(req.AddressLine), strings.TrimSpace(req.Phone), id, userID)
		if err != nil {
			http.Error(w, "住所更新失敗", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"message": "住所を更新しました"})

	case http.MethodDelete:
		if !sameOrigin(w, r) {
			return
		}
		id, err := strconv.Atoi(r.URL.Query().Get("id"))
		if err != nil || id <= 0 {
			http.Error(w, "Invalid id", http.StatusBadRequest)
			return
		}
		_, _ = db.Exec("DELETE FROM addresses WHERE id = ? AND user_id = ?", id, userID)
		writeJSON(w, http.StatusOK, map[string]string{"message": "住所を削除しました"})

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func resolveAddressSnapshot(userID int64, addressID int) string {
	if addressID <= 0 {
		return ""
	}
	var label, recipient, postal, line, phone string
	err := db.QueryRow("SELECT label, recipient, postal_code, address_line, phone FROM addresses WHERE id = ? AND user_id = ?", addressID, userID).
		Scan(&label, &recipient, &postal, &line, &phone)
	if err != nil {
		return ""
	}
	snap := fmt.Sprintf("[%s] 〒%s %s（%s 様）", label, postal, line, recipient)
	if phone != "" {
		snap += " TEL:" + phone
	}
	return snap
}

// ===== 16. 注文・発送のお知らせ =====
func notificationsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	userID, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return
	}
	rows, err := db.Query("SELECT id, title, body, is_read, created_at FROM notifications WHERE user_id = ? ORDER BY id DESC LIMIT 50", userID)
	if err != nil {
		http.Error(w, "お知らせ取得失敗", http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	type Notif struct {
		ID        int    `json:"id"`
		Title     string `json:"title"`
		Body      string `json:"body"`
		IsRead    bool   `json:"is_read"`
		CreatedAt string `json:"created_at"`
	}
	list := []Notif{}
	unread := 0
	for rows.Next() {
		var n Notif
		var ir int
		if err := rows.Scan(&n.ID, &n.Title, &n.Body, &ir, &n.CreatedAt); err == nil {
			n.IsRead = ir == 1
			if !n.IsRead {
				unread++
			}
			list = append(list, n)
		}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"unread_count": unread, "items": list})
}

func notificationsReadHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	userID, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return
	}
	if !sameOrigin(w, r) {
		return
	}
	_, _ = db.Exec("UPDATE notifications SET is_read = 1 WHERE user_id = ?", userID)
	writeJSON(w, http.StatusOK, map[string]string{"message": "既読にしました"})
}

// ===== 18. クーポン検証 =====
func calculateCouponDiscount(userID int64, code string, subtotal int) (int, string, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" {
		return 0, "", nil
	}
	var dtype string
	var dval, minAmt, active int
	var expiresAt string
	err := db.QueryRow("SELECT discount_type, discount_value, min_amount, expires_at, is_active FROM coupons WHERE code = ?", code).
		Scan(&dtype, &dval, &minAmt, &expiresAt, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", errors.New("無効なクーポンコードです")
	}
	if err != nil {
		return 0, "", errors.New("クーポン確認失敗")
	}
	if active != 1 {
		return 0, "", errors.New("このクーポンは現在利用できません")
	}
	today := time.Now().Format("2006-01-02")
	if expiresAt < today {
		return 0, "", errors.New("クーポンの有効期限が切れています")
	}
	if subtotal < minAmt {
		return 0, "", fmt.Errorf("このクーポンは¥%s以上の注文で利用できます", formatNumber(minAmt))
	}
	var used int
	if err := db.QueryRow("SELECT COUNT(*) FROM coupon_usages WHERE user_id = ? AND coupon_code = ?", userID, code).Scan(&used); err == nil && used > 0 {
		return 0, "", errors.New("このクーポンは既に使用済みです")
	}
	discount := 0
	if dtype == "percent" {
		discount = subtotal * dval / 100
	} else {
		discount = dval
	}
	if discount >= subtotal {
		discount = subtotal - 1
	}
	if discount < 0 {
		discount = 0
	}
	return discount, code, nil
}

func formatNumber(n int) string {
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		return s
	}
	var out []byte
	rem := len(s) % 3
	if rem > 0 {
		out = append(out, s[:rem]...)
	}
	for i := rem; i < len(s); i += 3 {
		if len(out) > 0 {
			out = append(out, ',')
		}
		out = append(out, s[i:i+3]...)
	}
	return string(out)
}

func validateCouponHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	userID, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return
	}
	var req struct {
		Code     string `json:"code"`
		Subtotal int    `json:"subtotal"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}
	discount, code, err := calculateCouponDiscount(userID, req.Code, req.Subtotal)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"code":            code,
		"discount_amount": discount,
		"final_amount":    req.Subtotal - discount,
	})
}

// ===== ほしい物リスト =====
func wishlistHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return
	}
	switch r.Method {
	case http.MethodGet:
		rows, err := db.Query(`SELECT p.id FROM wishlists w JOIN products p ON p.id = w.product_id
			WHERE w.user_id = ? AND p.is_active = 1 ORDER BY w.created_at DESC`, userID)
		if err != nil {
			http.Error(w, "ほしい物リスト取得失敗", http.StatusInternalServerError)
			return
		}
		defer rows.Close()
		ids := []int{}
		for rows.Next() {
			var pid int
			if err := rows.Scan(&pid); err == nil {
				ids = append(ids, pid)
			}
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"product_ids": ids})
	case http.MethodPost:
		if !sameOrigin(w, r) {
			return
		}
		var req struct {
			ProductID int `json:"product_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ProductID <= 0 {
			http.Error(w, "Invalid product_id", http.StatusBadRequest)
			return
		}
		var exists int
		if err := db.QueryRow("SELECT COUNT(*) FROM products WHERE id = ? AND is_active = 1", req.ProductID).Scan(&exists); err != nil || exists == 0 {
			http.Error(w, "商品が見つかりません", http.StatusNotFound)
			return
		}
		_, _ = db.Exec("INSERT OR IGNORE INTO wishlists (user_id, product_id) VALUES (?, ?)", userID, req.ProductID)
		writeJSON(w, http.StatusOK, map[string]string{"message": "ほしい物リストに追加しました"})
	case http.MethodDelete:
		if !sameOrigin(w, r) {
			return
		}
		pid, err := strconv.Atoi(r.URL.Query().Get("product_id"))
		if err != nil || pid <= 0 {
			http.Error(w, "Invalid product_id", http.StatusBadRequest)
			return
		}
		_, _ = db.Exec("DELETE FROM wishlists WHERE user_id = ? AND product_id = ?", userID, pid)
		writeJSON(w, http.StatusOK, map[string]string{"message": "ほしい物リストから解除しました"})
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func generateOrderGroupID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("ORD-%s-%s", time.Now().Format("20060102"), strings.ToUpper(hex.EncodeToString(b)))
}

// ===== 注文処理（単体・19.複数商品まとめ注文トランザクション） =====
func ordersHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		createOrderHandler(w, r)
	case http.MethodGet:
		getOrdersHandler(w, r)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func createOrderHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return
	}
	if !sameOrigin(w, r) {
		return
	}

	var req OrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid input", http.StatusBadRequest)
		return
	}
	if req.ProductID <= 0 || req.Quantity <= 0 {
		http.Error(w, "Invalid product_id or quantity", http.StatusBadRequest)
		return
	}

	addrSnap := resolveAddressSnapshot(userID, req.AddressID)
	groupID := generateOrderGroupID()

	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "Transaction error", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback()

	res, err := tx.Exec("UPDATE products SET stock = stock - ? WHERE id = ? AND is_active = 1 AND stock >= ?", req.Quantity, req.ProductID, req.Quantity)
	if err != nil {
		http.Error(w, "在庫更新失敗", http.StatusInternalServerError)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		http.Error(w, "在庫が不足しているか、商品が公開されていません", http.StatusConflict)
		return
	}

	result, err := tx.Exec("INSERT INTO orders (product_id, quantity, user_id, order_group_id, shipping_address) VALUES (?, ?, ?, ?, ?)",
		req.ProductID, req.Quantity, userID, groupID, addrSnap)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	id, _ := result.LastInsertId()
	addNotification(tx, userID, "注文を受け付けました", fmt.Sprintf("注文番号 %s を受け付けました。お支払い手続きをお進めください。", groupID))

	if err := tx.Commit(); err != nil {
		http.Error(w, "注文確定失敗", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusCreated, map[string]interface{}{"id": id, "order_group_id": groupID, "message": "注文しました"})
}

// 19. 複数商品を1つの注文番号にまとめて同じトランザクションで登録
func createBatchOrderHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	userID, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return
	}
	if !sameOrigin(w, r) {
		return
	}
	var req BatchOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Items) == 0 {
		http.Error(w, "商品が指定されていません", http.StatusBadRequest)
		return
	}

	addrSnap := resolveAddressSnapshot(userID, req.AddressID)
	groupID := generateOrderGroupID()

	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "Transaction error", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback()

	orderIDs := make([]int64, 0, len(req.Items))
	for _, it := range req.Items {
		if it.ProductID <= 0 || it.Quantity <= 0 {
			http.Error(w, "不正な商品または数量が含まれています", http.StatusBadRequest)
			return
		}
		var pname string
		_ = tx.QueryRow("SELECT name FROM products WHERE id = ?", it.ProductID).Scan(&pname)
		res, err := tx.Exec("UPDATE products SET stock = stock - ? WHERE id = ? AND is_active = 1 AND stock >= ?", it.Quantity, it.ProductID, it.Quantity)
		if err != nil {
			http.Error(w, "在庫更新失敗", http.StatusInternalServerError)
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			if pname == "" {
				pname = fmt.Sprintf("商品ID:%d", it.ProductID)
			}
			http.Error(w, fmt.Sprintf("「%s」の在庫が不足しているため、注文全体を中止しました", pname), http.StatusConflict)
			return
		}
		ins, err := tx.Exec("INSERT INTO orders (product_id, quantity, user_id, order_group_id, shipping_address) VALUES (?, ?, ?, ?, ?)",
			it.ProductID, it.Quantity, userID, groupID, addrSnap)
		if err != nil {
			http.Error(w, "注文登録失敗", http.StatusInternalServerError)
			return
		}
		oid, _ := ins.LastInsertId()
		orderIDs = append(orderIDs, oid)
	}

	addNotification(tx, userID, "まとめ注文を受け付けました", fmt.Sprintf("注文番号 %s（%d点）を受け付けました。", groupID, len(orderIDs)))

	if err := tx.Commit(); err != nil {
		http.Error(w, "注文確定失敗", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusCreated, map[string]interface{}{
		"order_ids":      orderIDs,
		"order_group_id": groupID,
		"message":        "注文を受け付けました",
	})
}

func getOrdersHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return
	}
	rows, err := db.Query(`SELECT orders.id, orders.order_group_id, orders.product_id, products.name, products.price, orders.quantity,
 COALESCE((SELECT pay.amount FROM payments pay WHERE pay.order_id = orders.id ORDER BY pay.id DESC LIMIT 1), products.price * orders.quantity),
 COALESCE((SELECT pay.coupon_code FROM payments pay WHERE pay.order_id = orders.id ORDER BY pay.id DESC LIMIT 1), ''),
 orders.created_at, orders.shipping_status,
 COALESCE((SELECT pay.status FROM payments pay WHERE pay.order_id = orders.id ORDER BY pay.id DESC LIMIT 1), 'unpaid'),
 orders.carrier, orders.tracking_number, orders.shipping_address,
 orders.exchange_target_id, COALESCE((SELECT tp.name FROM products tp WHERE tp.id = orders.exchange_target_id), ''), orders.exchange_status
 FROM orders JOIN products ON orders.product_id = products.id
 WHERE orders.user_id = ? ORDER BY orders.id DESC`, userID)
	if err != nil {
		http.Error(w, "注文履歴取得失敗", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	orders := []OrderResponse{}
	for rows.Next() {
		var o OrderResponse
		if err := rows.Scan(&o.ID, &o.OrderGroupID, &o.ProductID, &o.ProductName, &o.Price, &o.Quantity,
			&o.PaidAmount, &o.CouponCode, &o.CreatedAt, &o.ShippingStatus, &o.PaymentStatus,
			&o.Carrier, &o.TrackingNumber, &o.ShippingAddress,
			&o.ExchangeTargetID, &o.ExchangeTargetName, &o.ExchangeStatus); err != nil {
			http.Error(w, "注文履歴取得失敗", http.StatusInternalServerError)
			return
		}
		orders = append(orders, o)
	}
	writeJSON(w, http.StatusOK, orders)
}

// ===== 決済処理（18. クーポン割引対応） =====
func createPaymentHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	userID, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return
	}
	if !sameOrigin(w, r) {
		return
	}
	var req PaymentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid input", 400)
		return
	}
	if len(req.OrderIDs) == 0 || (req.Method != "credit" && req.Method != "bank" && req.Method != "cod" && req.Method != "qr") {
		http.Error(w, "Invalid payment parameters", 400)
		return
	}
	seen := map[int]bool{}
	for _, id := range req.OrderIDs {
		if id <= 0 || seen[id] {
			http.Error(w, "Invalid order IDs", 400)
			return
		}
		seen[id] = true
	}

	// 各注文の小計を事前確認してクーポン割引を計算
	type orderInfo struct {
		id       int
		subtotal int
		groupID  string
	}
	infos := make([]orderInfo, 0, len(req.OrderIDs))
	totalSubtotal := 0
	for _, id := range req.OrderIDs {
		var sub int
		var st, gid string
		err := db.QueryRow(`SELECT CAST(products.price AS INTEGER) * CAST(orders.quantity AS INTEGER), orders.shipping_status, orders.order_group_id
			FROM orders JOIN products ON orders.product_id = products.id WHERE orders.id = ? AND orders.user_id = ?`, id, userID).Scan(&sub, &st, &gid)
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "Order not found", 404)
			return
		}
		if err != nil || sub <= 0 {
			http.Error(w, "Invalid order amount", 400)
			return
		}
		if st != "受付" {
			http.Error(w, "この注文は決済できません", 409)
			return
		}
		infos = append(infos, orderInfo{id: id, subtotal: sub, groupID: gid})
		totalSubtotal += sub
	}

	totalDiscount, validCode, err := calculateCouponDiscount(userID, req.CouponCode, totalSubtotal)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}

	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "Transaction error", 500)
		return
	}
	defer tx.Rollback()

	remainingDiscount := totalDiscount
	for i, info := range infos {
		var count int
		if err := tx.QueryRow("SELECT COUNT(*) FROM payments WHERE order_id = ?", info.id).Scan(&count); err != nil || count != 0 {
			http.Error(w, "Already paid", 409)
			return
		}
		itemDiscount := 0
		if totalDiscount > 0 {
			if i == len(infos)-1 {
				itemDiscount = remainingDiscount
			} else {
				itemDiscount = totalDiscount * info.subtotal / totalSubtotal
				remainingDiscount -= itemDiscount
			}
		}
		finalAmt := info.subtotal - itemDiscount
		if finalAmt < 1 {
			finalAmt = 1
		}
		if _, err := tx.Exec("INSERT INTO payments (order_id, amount, method, status, coupon_code, discount_amount) VALUES (?, ?, ?, 'paid', ?, ?)",
			info.id, finalAmt, req.Method, validCode, itemDiscount); err != nil {
			http.Error(w, "Payment insert failed", 500)
			return
		}
	}

	if validCode != "" {
		if _, err := tx.Exec("INSERT INTO coupon_usages (user_id, coupon_code, order_group_id) VALUES (?, ?, ?)",
			userID, validCode, infos[0].groupID); err != nil {
			http.Error(w, "クーポン使用記録失敗（使用済みの可能性があります）", 409)
			return
		}
	}

	addNotification(tx, userID, "お支払いが完了しました", fmt.Sprintf("注文番号 %s の決済（¥%s）が完了しました。", infos[0].groupID, formatNumber(totalSubtotal-totalDiscount)))

	if err := tx.Commit(); err != nil {
		http.Error(w, "Payment commit failed", 500)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]interface{}{
		"message":      "決済が完了しました",
		"status":       "paid",
		"final_amount": totalSubtotal - totalDiscount,
	})
}

func currentUserID(r *http.Request) (int64, bool) {
	cookie, err := r.Cookie("session_id")
	if err != nil || cookie.Value == "" {
		return 0, false
	}
	var id int64
	err = db.QueryRow("SELECT user_id FROM sessions WHERE token = ?", cookie.Value).Scan(&id)
	return id, err == nil
}

func registerHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		http.Error(w, "Invalid JSON", 400)
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || len(req.Password) < 8 || len([]byte(req.Password)) > 72 {
		http.Error(w, "ユーザー名と8～72バイトのパスワードを入力してください", 400)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		http.Error(w, "登録処理失敗", 500)
		return
	}
	_, err = db.Exec("INSERT INTO users (username, password_hash) VALUES (?, ?)", req.Username, string(hash))
	if err != nil {
		http.Error(w, "ユーザー名が使用できません", 409)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"message": "会員登録しました"})
}

func loginHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		http.Error(w, "Invalid JSON", 400)
		return
	}
	var id int64
	var hash string
	err := db.QueryRow("SELECT id, password_hash FROM users WHERE username = ?", strings.TrimSpace(req.Username)).Scan(&id, &hash)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil {
		http.Error(w, "ユーザー名またはパスワードが違います", 401)
		return
	}
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		http.Error(w, "セッション作成失敗", 500)
		return
	}
	token := hex.EncodeToString(random)
	if _, err := db.Exec("INSERT INTO sessions (token, user_id) VALUES (?, ?)", token, id); err != nil {
		http.Error(w, "セッション保存失敗", 500)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "session_id", Value: token, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode})
	writeJSON(w, http.StatusOK, map[string]string{"message": "ログインしました"})
}

func meHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", 405)
		return
	}
	id, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインしていません", 401)
		return
	}
	var username string
	var isAdmin int
	if err := db.QueryRow("SELECT username, is_admin FROM users WHERE id = ?", id).Scan(&username, &isAdmin); err != nil {
		http.Error(w, "ユーザーが見つかりません", 401)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"id": id, "username": username, "is_admin": isAdmin == 1})
}

func logoutHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	if cookie, err := r.Cookie("session_id"); err == nil {
		_, _ = db.Exec("DELETE FROM sessions WHERE token = ?", cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: "session_id", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode})
	writeJSON(w, http.StatusOK, map[string]string{"message": "ログアウトしました"})
}

// ===== 商品管理（複数画像最大8枚・カテゴリ・説明） =====
func addColumnIfMissing(table, column, definition string) {
	var n int
	q := fmt.Sprintf("SELECT COUNT(*) FROM pragma_table_info('%s') WHERE name = ?", table)
	if err := db.QueryRow(q, column).Scan(&n); err != nil {
		log.Fatal("列確認失敗: ", err)
	}
	if n == 0 {
		if _, err := db.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, definition)); err != nil {
			log.Fatalf("%s.%s の追加に失敗: %v", table, column, err)
		}
	}
}

func imageURL(name sql.NullString) string {
	if name.Valid && imageNameRe.MatchString(name.String) {
		return "/uploads/" + name.String
	}
	return ""
}

func requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	id, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインしてください", http.StatusUnauthorized)
		return false
	}
	var isAdmin int
	if err := db.QueryRow("SELECT is_admin FROM users WHERE id = ?", id).Scan(&isAdmin); err != nil || isAdmin != 1 {
		http.Error(w, "管理者権限がありません", http.StatusForbidden)
		return false
	}
	return true
}

func setAdmin(username string) error {
	username = strings.TrimSpace(username)
	if username == "" {
		return errors.New("管理者IDを指定してください")
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return errors.New("パスワード入力にはターミナルで実行してください")
	}
	fmt.Print("管理者パスワード（8～72バイト／入力しても表示されません）: ")
	pw1, err := term.ReadPassword(fd)
	fmt.Println()
	if err != nil {
		return err
	}
	fmt.Print("確認のためもう一度入力してください: ")
	pw2, err := term.ReadPassword(fd)
	fmt.Println()
	if err != nil {
		return err
	}
	if !bytes.Equal(pw1, pw2) {
		return errors.New("パスワードが一致しません")
	}
	if len(pw1) < 8 || len(pw1) > 72 {
		return errors.New("パスワードは8～72バイトにしてください")
	}
	hash, err := bcrypt.GenerateFromPassword(pw1, bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	res, err := db.Exec("UPDATE users SET password_hash = ?, is_admin = 1 WHERE username = ?", string(hash), username)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := db.Exec("INSERT INTO users (username, password_hash, is_admin) VALUES (?, ?, 1)", username, string(hash)); err != nil {
			return err
		}
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func validateProduct(name string, price, stock int, category, description string, imageFiles []string) error {
	if n := utf8.RuneCountInString(name); n < 1 || n > 100 {
		return errors.New("商品名は1～100文字で入力してください")
	}
	if price < 1 || price > 10000000 {
		return errors.New("価格は1～10,000,000円で入力してください")
	}
	if stock < 0 || stock > 1000000 {
		return errors.New("在庫数量は0～1,000,000で入力してください")
	}
	if utf8.RuneCountInString(category) > 50 {
		return errors.New("カテゴリは50文字以内で入力してください")
	}
	if utf8.RuneCountInString(description) > 1000 {
		return errors.New("商品説明は1000文字以内で入力してください")
	}
	if len(imageFiles) > maxProductImages {
		return fmt.Errorf("商品画像は最大%d枚まで登録できます", maxProductImages)
	}
	for _, fn := range imageFiles {
		if fn != "" && !imageNameRe.MatchString(fn) {
			return errors.New("画像ファイル名が不正です")
		}
	}
	return nil
}

func saveProductImages(tx *sql.Tx, productID int64, files []string) error {
	if _, err := tx.Exec("DELETE FROM product_images WHERE product_id = ?", productID); err != nil {
		return err
	}
	for idx, fn := range files {
		if fn == "" {
			continue
		}
		if _, err := tx.Exec("INSERT INTO product_images (product_id, filename, sort_order) VALUES (?, ?, ?)", productID, fn, idx); err != nil {
			return err
		}
	}
	return nil
}

func adminProductsHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		rows, err := db.Query("SELECT id, name, price, stock, image_filename, is_active, description, category FROM products ORDER BY id")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer rows.Close()
		list := []AdminProduct{}
		for rows.Next() {
			var p AdminProduct
			var img sql.NullString
			if err := rows.Scan(&p.ID, &p.Name, &p.Price, &p.Stock, &img, &p.IsActive, &p.Description, &p.Category); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			p.Image = imageURL(img)
			if p.Image != "" {
				p.ImageFilename = img.String
			}
			list = append(list, p)
		}
		for i := range list {
			files := fetchProductImageFilenames(list[i].ID)
			list[i].ImageFiles = files
			list[i].Images = filenamesToURLs(files)
			if len(list[i].Images) > 0 {
				list[i].Image = list[i].Images[0]
				list[i].ImageFilename = files[0]
			} else if list[i].ImageFilename != "" {
				list[i].ImageFiles = []string{list[i].ImageFilename}
				list[i].Images = []string{list[i].Image}
			} else {
				list[i].ImageFiles = []string{}
				list[i].Images = []string{}
			}
		}
		writeJSON(w, http.StatusOK, list)

	case http.MethodPost:
		var in ProductInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Name == nil || in.Price == nil {
			http.Error(w, "商品名と価格を入力してください", http.StatusBadRequest)
			return
		}
		name := strings.TrimSpace(*in.Name)
		stock := 0
		if in.Stock != nil {
			stock = *in.Stock
		}
		category := ""
		if in.Category != nil {
			category = strings.TrimSpace(*in.Category)
		}
		description := ""
		if in.Description != nil {
			description = strings.TrimSpace(*in.Description)
		}
		var imageFiles []string
		if in.ImageFilenames != nil {
			for _, fn := range *in.ImageFilenames {
				if fn != "" {
					imageFiles = append(imageFiles, fn)
				}
			}
		} else if in.ImageFilename != nil && *in.ImageFilename != "" {
			imageFiles = []string{*in.ImageFilename}
		}
		if err := validateProduct(name, *in.Price, stock, category, description, imageFiles); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var primaryImg interface{}
		if len(imageFiles) > 0 {
			primaryImg = imageFiles[0]
		}
		tx, err := db.Begin()
		if err != nil {
			http.Error(w, "トランザクション開始失敗", http.StatusInternalServerError)
			return
		}
		defer tx.Rollback()
		res, err := tx.Exec("INSERT INTO products (name, price, stock, image_filename, is_active, description, category) VALUES (?, ?, ?, ?, 1, ?, ?)",
			name, *in.Price, stock, primaryImg, description, category)
		if err != nil {
			http.Error(w, "商品登録に失敗しました", http.StatusInternalServerError)
			return
		}
		id, _ := res.LastInsertId()
		if err := saveProductImages(tx, id, imageFiles); err != nil {
			http.Error(w, "商品画像の保存に失敗しました", http.StatusInternalServerError)
			return
		}
		if err := tx.Commit(); err != nil {
			http.Error(w, "商品登録の確定に失敗しました", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]interface{}{"id": id, "message": "商品を登録しました"})

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func adminProductHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	id, err := strconv.Atoi(r.URL.Query().Get("id"))
	if err != nil || id <= 0 {
		http.Error(w, "Invalid id parameter", http.StatusBadRequest)
		return
	}

	switch r.Method {
	case http.MethodDelete:
		res, err := db.Exec("UPDATE products SET is_active = 0 WHERE id = ?", id)
		if err != nil {
			http.Error(w, "非表示に失敗しました", http.StatusInternalServerError)
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			http.Error(w, "Product not found", http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"message": "商品を非表示にしました"})

	case http.MethodPut:
		var in ProductInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "Invalid JSON", http.StatusBadRequest)
			return
		}
		var name, description, category string
		var price, stock, isActive int
		var img sql.NullString
		err := db.QueryRow("SELECT name, price, stock, image_filename, is_active, description, category FROM products WHERE id = ?", id).
			Scan(&name, &price, &stock, &img, &isActive, &description, &category)
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "Product not found", http.StatusNotFound)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if in.Name != nil {
			name = strings.TrimSpace(*in.Name)
		}
		if in.Price != nil {
			price = *in.Price
		}
		if in.Stock != nil {
			stock = *in.Stock
		}
		if in.Category != nil {
			category = strings.TrimSpace(*in.Category)
		}
		if in.Description != nil {
			description = strings.TrimSpace(*in.Description)
		}
		existingFiles := fetchProductImageFilenames(id)
		if len(existingFiles) == 0 && img.Valid && img.String != "" {
			existingFiles = []string{img.String}
		}
		updateImages := false
		if in.ImageFilenames != nil {
			updateImages = true
			existingFiles = []string{}
			for _, fn := range *in.ImageFilenames {
				if fn != "" {
					existingFiles = append(existingFiles, fn)
				}
			}
		} else if in.ImageFilename != nil {
			updateImages = true
			if *in.ImageFilename == "" {
				existingFiles = []string{}
			} else {
				existingFiles = []string{*in.ImageFilename}
			}
		}
		if err := validateProduct(name, price, stock, category, description, existingFiles); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var imgValue interface{}
		if len(existingFiles) > 0 {
			imgValue = existingFiles[0]
		}
		tx, err := db.Begin()
		if err != nil {
			http.Error(w, "トランザクション開始失敗", http.StatusInternalServerError)
			return
		}
		defer tx.Rollback()
		if _, err := tx.Exec("UPDATE products SET name = ?, price = ?, stock = ?, image_filename = ?, is_active = ?, description = ?, category = ? WHERE id = ?",
			name, price, stock, imgValue, isActive, description, category, id); err != nil {
			http.Error(w, "商品変更に失敗しました", http.StatusInternalServerError)
			return
		}
		if updateImages {
			if err := saveProductImages(tx, int64(id), existingFiles); err != nil {
				http.Error(w, "商品画像の更新に失敗しました", http.StatusInternalServerError)
				return
			}
		}
		if err := tx.Commit(); err != nil {
			http.Error(w, "商品変更の確定に失敗しました", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"message": "商品を変更しました"})

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func adminUploadHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadSize+(1<<20))
	if err := r.ParseMultipartForm(maxUploadSize); err != nil {
		http.Error(w, "画像が大きすぎます（5MBまで）", http.StatusBadRequest)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("image")
	if err != nil {
		http.Error(w, "画像ファイルを選択してください", http.StatusBadRequest)
		return
	}
	defer file.Close()
	if header.Size <= 0 || header.Size > maxUploadSize {
		http.Error(w, "画像は5MB以下にしてください", http.StatusBadRequest)
		return
	}
	head := make([]byte, 512)
	n, err := io.ReadFull(file, head)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		http.Error(w, "画像を読み込めません", http.StatusBadRequest)
		return
	}
	ext := ""
	switch http.DetectContentType(head[:n]) {
	case "image/jpeg":
		ext = ".jpg"
	case "image/png":
		ext = ".png"
	case "image/webp":
		ext = ".webp"
	default:
		http.Error(w, "JPEG・PNG・WebPの画像だけアップロードできます", http.StatusBadRequest)
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		http.Error(w, "画像を読み込めません", http.StatusInternalServerError)
		return
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		http.Error(w, "ファイル名作成失敗", http.StatusInternalServerError)
		return
	}
	filename := hex.EncodeToString(random) + ext
	if err := os.MkdirAll(uploadDir, 0755); err != nil {
		http.Error(w, "保存先フォルダを作成できません", http.StatusInternalServerError)
		return
	}
	dstPath := filepath.Join(uploadDir, filename)
	dst, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		http.Error(w, "画像を保存できません", http.StatusInternalServerError)
		return
	}
	_, copyErr := io.Copy(dst, io.LimitReader(file, maxUploadSize+1))
	closeErr := dst.Close()
	if copyErr != nil || closeErr != nil {
		os.Remove(dstPath)
		http.Error(w, "画像を保存できません", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"filename": filename, "url": "/uploads/" + filename})
}

// ===== 配送管理（14. 追跡番号・配達済み表示 / 20. 交換承認） =====
type ShipmentResponse struct {
	ID                 int64  `json:"id"`
	OrderGroupID       string `json:"order_group_id"`
	ProductName        string `json:"product_name"`
	Quantity           int    `json:"quantity"`
	CreatedAt          string `json:"created_at"`
	ShippingStatus     string `json:"shipping_status"`
	PaymentStatus      string `json:"payment_status"`
	Carrier            string `json:"carrier"`
	TrackingNumber     string `json:"tracking_number"`
	ShippingAddress    string `json:"shipping_address"`
	ExchangeTargetID   int    `json:"exchange_target_id"`
	ExchangeTargetName string `json:"exchange_target_name"`
	ExchangeStatus     string `json:"exchange_status"`
}

func adminShipmentsHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", 405)
		return
	}
	rows, err := db.Query(`SELECT o.id, o.order_group_id, p.name, o.quantity, o.created_at, o.shipping_status,
 COALESCE((SELECT pay.status FROM payments pay WHERE pay.order_id=o.id ORDER BY pay.id DESC LIMIT 1), 'unpaid'),
 o.carrier, o.tracking_number, o.shipping_address,
 o.exchange_target_id, COALESCE((SELECT tp.name FROM products tp WHERE tp.id=o.exchange_target_id), ''), o.exchange_status
 FROM orders o JOIN products p ON p.id=o.product_id ORDER BY o.id DESC`)
	if err != nil {
		http.Error(w, "配送一覧取得失敗", 500)
		return
	}
	defer rows.Close()
	items := []ShipmentResponse{}
	for rows.Next() {
		var item ShipmentResponse
		if err := rows.Scan(&item.ID, &item.OrderGroupID, &item.ProductName, &item.Quantity, &item.CreatedAt, &item.ShippingStatus, &item.PaymentStatus,
			&item.Carrier, &item.TrackingNumber, &item.ShippingAddress,
			&item.ExchangeTargetID, &item.ExchangeTargetName, &item.ExchangeStatus); err != nil {
			http.Error(w, "配送一覧取得失敗", 500)
			return
		}
		items = append(items, item)
	}
	writeJSON(w, 200, items)
}

func adminDispatchHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	if !sameOrigin(w, r) {
		return
	}
	var req struct {
		OrderID        int64  `json:"order_id"`
		Carrier        string `json:"carrier"`
		TrackingNumber string `json:"tracking_number"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || req.OrderID <= 0 {
		http.Error(w, "有効なorder_idを指定してください", 400)
		return
	}
	carrier := strings.TrimSpace(req.Carrier)
	tracking := strings.TrimSpace(req.TrackingNumber)

	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "Transaction error", 500)
		return
	}
	defer tx.Rollback()

	var userID int64
	var gid string
	_ = tx.QueryRow("SELECT COALESCE(user_id, 0), order_group_id FROM orders WHERE id = ?", req.OrderID).Scan(&userID, &gid)

	result, err := tx.Exec(`UPDATE orders SET shipping_status='発送済み', carrier=?, tracking_number=?
 WHERE id=? AND shipping_status='受付'
 AND EXISTS(SELECT 1 FROM payments WHERE payments.order_id=orders.id AND payments.status='paid')`, carrier, tracking, req.OrderID)
	if err != nil {
		http.Error(w, "発送更新失敗", 500)
		return
	}
	if n, _ := result.RowsAffected(); n != 1 {
		http.Error(w, "注文が存在しない、未決済、または発送済みです", 409)
		return
	}

	msg := fmt.Sprintf("注文番号 %s の商品を発送しました。", gid)
	if carrier != "" || tracking != "" {
		msg += fmt.Sprintf("（配送業者: %s / 追跡番号: %s）", carrier, tracking)
	}
	addNotification(tx, userID, "商品を発送しました", msg)

	if err := tx.Commit(); err != nil {
		http.Error(w, "確定失敗", 500)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"order_id": req.OrderID, "shipping_status": "発送済み"})
}

// 14. 配達済み更新
func adminDeliverHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	if !sameOrigin(w, r) {
		return
	}
	orderID, ok := readOrderID(w, r)
	if !ok {
		return
	}
	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "Transaction error", 500)
		return
	}
	defer tx.Rollback()

	var userID int64
	var gid string
	_ = tx.QueryRow("SELECT COALESCE(user_id, 0), order_group_id FROM orders WHERE id = ?", orderID).Scan(&userID, &gid)

	result, err := tx.Exec("UPDATE orders SET shipping_status='配達済み' WHERE id=? AND shipping_status='発送済み'", orderID)
	if err != nil {
		http.Error(w, "配達完了更新失敗", 500)
		return
	}
	if n, _ := result.RowsAffected(); n != 1 {
		http.Error(w, "発送済みの注文のみ配達済みにできます", 409)
		return
	}
	addNotification(tx, userID, "配達が完了しました", fmt.Sprintf("注文番号 %s の商品が配達済みになりました。", gid))
	if err := tx.Commit(); err != nil {
		http.Error(w, "確定失敗", 500)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"order_id": orderID, "shipping_status": "配達済み"})
}

// ===== キャンセル・返品・交換 =====
func sameOrigin(w http.ResponseWriter, r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		http.Error(w, "Originヘッダーが必要です", 403)
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host != r.Host || (u.Scheme != "http" && u.Scheme != "https") {
		http.Error(w, "Originが一致しません", 403)
		return false
	}
	return true
}

func readOrderID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	var req struct {
		OrderID int64 `json:"order_id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.OrderID <= 0 {
		http.Error(w, "有効なorder_idを指定してください", 400)
		return 0, false
	}
	return req.OrderID, true
}

func cancelOrderHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	userID, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return
	}
	if !sameOrigin(w, r) {
		return
	}
	orderID, ok := readOrderID(w, r)
	if !ok {
		return
	}
	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "Transaction error", 500)
		return
	}
	defer tx.Rollback()

	var productID int64
	var quantity int
	var status, gid string
	err = tx.QueryRow("SELECT product_id, quantity, shipping_status, order_group_id FROM orders WHERE id = ? AND user_id = ?", orderID, userID).
		Scan(&productID, &quantity, &status, &gid)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "注文が見つかりません", 404)
		return
	}
	if err != nil || status != "受付" {
		http.Error(w, "未発送の注文のみキャンセルできます", 409)
		return
	}
	res, err := tx.Exec("UPDATE orders SET shipping_status = 'キャンセル済み' WHERE id = ? AND user_id = ? AND shipping_status = '受付'", orderID, userID)
	if err != nil {
		http.Error(w, "キャンセル失敗", 500)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		http.Error(w, "この注文はキャンセルできません", 409)
		return
	}
	if _, err := tx.Exec("UPDATE products SET stock = stock + ? WHERE id = ?", quantity, productID); err != nil {
		http.Error(w, "在庫戻し失敗", 500)
		return
	}
	if _, err := tx.Exec("UPDATE payments SET status = 'refunded' WHERE order_id = ? AND status = 'paid'", orderID); err != nil {
		http.Error(w, "返金処理失敗", 500)
		return
	}
	addNotification(tx, userID, "注文をキャンセルしました", fmt.Sprintf("注文番号 %s（明細ID:%d）をキャンセルしました。", gid, orderID))
	if err := tx.Commit(); err != nil {
		http.Error(w, "キャンセル確定失敗", 500)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"order_id": orderID, "shipping_status": "キャンセル済み"})
}

func returnOrderHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	userID, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return
	}
	if !sameOrigin(w, r) {
		return
	}
	orderID, ok := readOrderID(w, r)
	if !ok {
		return
	}
	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "Transaction error", 500)
		return
	}
	defer tx.Rollback()

	var status, gid string
	err = tx.QueryRow("SELECT shipping_status, order_group_id FROM orders WHERE id = ? AND user_id = ?", orderID, userID).Scan(&status, &gid)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "注文が見つかりません", 404)
		return
	}
	if err != nil {
		http.Error(w, "注文確認失敗", 500)
		return
	}
	res, err := tx.Exec(`UPDATE orders SET shipping_status = '返品申請中'
 WHERE id = ? AND user_id = ? AND shipping_status IN ('発送済み', '配達済み')
 AND (SELECT pay.status FROM payments pay WHERE pay.order_id = orders.id ORDER BY pay.id DESC LIMIT 1) = 'paid'`, orderID, userID)
	if err != nil {
		http.Error(w, "返品申請失敗", 500)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		http.Error(w, "発送済み・配達済みかつ決済済みの注文のみ返品申請できます", 409)
		return
	}
	addNotification(tx, userID, "返品申請を受け付けました", fmt.Sprintf("注文番号 %s の返品申請を受け付けました。管理者の確認をお待ちください。", gid))
	if err := tx.Commit(); err != nil {
		http.Error(w, "返品申請確定失敗", 500)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"order_id": orderID, "shipping_status": "返品申請中"})
}

func adminReturnApproveHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	if !sameOrigin(w, r) {
		return
	}
	orderID, ok := readOrderID(w, r)
	if !ok {
		return
	}
	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "Transaction error", 500)
		return
	}
	defer tx.Rollback()

	var productID, userID int64
	var quantity int
	var status, gid string
	err = tx.QueryRow("SELECT product_id, quantity, shipping_status, COALESCE(user_id, 0), order_group_id FROM orders WHERE id = ?", orderID).
		Scan(&productID, &quantity, &status, &userID, &gid)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "注文が見つかりません", 404)
		return
	}
	if err != nil || status != "返品申請中" {
		http.Error(w, "返品申請中の注文のみ承認できます", 409)
		return
	}
	var paymentID int64
	var paymentStatus string
	var paidAmt int
	err = tx.QueryRow("SELECT id, status, amount FROM payments WHERE order_id = ? ORDER BY id DESC LIMIT 1", orderID).Scan(&paymentID, &paymentStatus, &paidAmt)
	if err != nil || paymentStatus != "paid" {
		http.Error(w, "決済済みではないため返金できません", 409)
		return
	}
	res, err := tx.Exec("UPDATE orders SET shipping_status = '返品済み' WHERE id = ? AND shipping_status = '返品申請中'", orderID)
	if err != nil {
		http.Error(w, "返品承認失敗", 500)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		http.Error(w, "返品承認できません", 409)
		return
	}
	if _, err := tx.Exec("UPDATE products SET stock = stock + ? WHERE id = ?", quantity, productID); err != nil {
		http.Error(w, "在庫戻し失敗", 500)
		return
	}
	res, err = tx.Exec("UPDATE payments SET status = 'refunded' WHERE id = ? AND status = 'paid'", paymentID)
	if err != nil || func() int64 { n, _ := res.RowsAffected(); return n }() != 1 {
		http.Error(w, "返金処理できません", 409)
		return
	}
	addNotification(tx, userID, "返品が承認・返金されました", fmt.Sprintf("注文番号 %s の返品が承認され、¥%s を返金処理しました。", gid, formatNumber(paidAmt)))
	if err := tx.Commit(); err != nil {
		http.Error(w, "返品承認確定失敗", 500)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"order_id": orderID, "shipping_status": "返品済み", "payment_status": "refunded"})
}

func adminReturnRejectHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	if !sameOrigin(w, r) {
		return
	}
	orderID, ok := readOrderID(w, r)
	if !ok {
		return
	}
	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "Transaction error", 500)
		return
	}
	defer tx.Rollback()
	var userID int64
	var gid string
	_ = tx.QueryRow("SELECT COALESCE(user_id, 0), order_group_id FROM orders WHERE id = ?", orderID).Scan(&userID, &gid)

	res, err := tx.Exec("UPDATE orders SET shipping_status = '返品却下' WHERE id = ? AND shipping_status = '返品申請中'", orderID)
	if err != nil {
		http.Error(w, "返品却下失敗", 500)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		http.Error(w, "返品申請中の注文のみ却下できます", 409)
		return
	}
	addNotification(tx, userID, "返品申請が却下されました", fmt.Sprintf("注文番号 %s の返品申請は承認されませんでした。", gid))
	if err := tx.Commit(); err != nil {
		http.Error(w, "確定失敗", 500)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"order_id": orderID, "shipping_status": "返品却下"})
}

func adminRefundFailHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	if !sameOrigin(w, r) {
		return
	}
	orderID, ok := readOrderID(w, r)
	if !ok {
		return
	}
	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "Transaction error", 500)
		return
	}
	defer tx.Rollback()
	var status string
	if err := tx.QueryRow("SELECT shipping_status FROM orders WHERE id = ?", orderID).Scan(&status); err != nil || status != "返品申請中" {
		http.Error(w, "返品申請中の注文のみ記録できます", 409)
		return
	}
	var paymentID int64
	var paymentStatus string
	if err := tx.QueryRow("SELECT id, status FROM payments WHERE order_id = ? ORDER BY id DESC LIMIT 1", orderID).Scan(&paymentID, &paymentStatus); err != nil || paymentStatus != "paid" {
		http.Error(w, "決済済みの注文のみ返金失敗を記録できます", 409)
		return
	}
	res, err := tx.Exec("UPDATE payments SET status = 'refund_failed' WHERE id = ? AND status = 'paid'", paymentID)
	if err != nil || func() int64 { n, _ := res.RowsAffected(); return n }() != 1 {
		http.Error(w, "返金失敗を記録できません", 409)
		return
	}
	if err := tx.Commit(); err != nil {
		http.Error(w, "確定失敗", 500)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"order_id": orderID, "payment_status": "refund_failed"})
}

// ===== 20. 別商品・別サイズへの交換 =====
func requestExchangeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	userID, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return
	}
	if !sameOrigin(w, r) {
		return
	}
	var req struct {
		OrderID         int64 `json:"order_id"`
		TargetProductID int   `json:"target_product_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.OrderID <= 0 || req.TargetProductID <= 0 {
		http.Error(w, "交換先の商品を選択してください", 400)
		return
	}

	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "Transaction error", 500)
		return
	}
	defer tx.Rollback()

	var currentProdID, quantity int
	var status, gid, exStatus string
	err = tx.QueryRow("SELECT product_id, quantity, shipping_status, order_group_id, exchange_status FROM orders WHERE id = ? AND user_id = ?", req.OrderID, userID).
		Scan(&currentProdID, &quantity, &status, &gid, &exStatus)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "注文が見つかりません", 404)
		return
	}
	if err != nil {
		http.Error(w, "注文確認失敗", 500)
		return
	}
	if currentProdID == req.TargetProductID {
		http.Error(w, "同じ商品には交換できません", 400)
		return
	}
	if exStatus == "交換申請中" || exStatus == "交換完了" {
		http.Error(w, "この注文は既に交換処理済みです", 409)
		return
	}
	var targetActive, targetStock int
	var targetName string
	if err := tx.QueryRow("SELECT name, is_active, stock FROM products WHERE id = ?", req.TargetProductID).Scan(&targetName, &targetActive, &targetStock); err != nil || targetActive != 1 {
		http.Error(w, "交換先の商品が見つかりません", 404)
		return
	}
	if targetStock < quantity {
		http.Error(w, "交換先の在庫が不足しています", 409)
		return
	}

	res, err := tx.Exec(`UPDATE orders SET shipping_status = '交換申請中', exchange_target_id = ?, exchange_status = '交換申請中'
		WHERE id = ? AND user_id = ? AND shipping_status IN ('発送済み', '配達済み')
		AND (SELECT pay.status FROM payments pay WHERE pay.order_id = orders.id ORDER BY pay.id DESC LIMIT 1) = 'paid'`,
		req.TargetProductID, req.OrderID, userID)
	if err != nil {
		http.Error(w, "交換申請失敗", 500)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		http.Error(w, "発送済み・配達済みかつ決済済みの注文のみ交換申請できます", 409)
		return
	}
	addNotification(tx, userID, "交換申請を受け付けました", fmt.Sprintf("注文番号 %s の「%s」への交換申請を受け付けました。", gid, targetName))
	if err := tx.Commit(); err != nil {
		http.Error(w, "確定失敗", 500)
		return
	}
	writeJSON(w, 200, map[string]string{"message": "交換を申請しました"})
}

func adminExchangeApproveHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	if !sameOrigin(w, r) {
		return
	}
	orderID, ok := readOrderID(w, r)
	if !ok {
		return
	}

	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "Transaction error", 500)
		return
	}
	defer tx.Rollback()

	var origProdID, targetProdID, quantity int
	var userID int64
	var status, exStatus, gid string
	err = tx.QueryRow("SELECT product_id, exchange_target_id, quantity, COALESCE(user_id, 0), shipping_status, exchange_status, order_group_id FROM orders WHERE id = ?", orderID).
		Scan(&origProdID, &targetProdID, &quantity, &userID, &status, &exStatus, &gid)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "注文が見つかりません", 404)
		return
	}
	if err != nil || status != "交換申請中" || exStatus != "交換申請中" || targetProdID <= 0 {
		http.Error(w, "交換申請中の注文のみ承認できます（二重承認防止）", 409)
		return
	}

	// 1. 交換先の在庫を原子的に確保（在庫切れなら失敗してロールバック）
	resTarget, err := tx.Exec("UPDATE products SET stock = stock - ? WHERE id = ? AND is_active = 1 AND stock >= ?", quantity, targetProdID, quantity)
	if err != nil {
		http.Error(w, "交換先在庫更新失敗", 500)
		return
	}
	if n, _ := resTarget.RowsAffected(); n != 1 {
		http.Error(w, "交換先商品が在庫切れのため承認できません", 409)
		return
	}

	// 2. 交換元の在庫を戻す
	if _, err := tx.Exec("UPDATE products SET stock = stock + ? WHERE id = ?", quantity, origProdID); err != nil {
		http.Error(w, "交換元在庫戻し失敗", 500)
		return
	}

	// 3. 注文のステータスと商品を更新
	resOrd, err := tx.Exec("UPDATE orders SET product_id = ?, shipping_status = '交換発送済み', exchange_status = '交換完了' WHERE id = ? AND shipping_status = '交換申請中'",
		targetProdID, orderID)
	if err != nil || func() int64 { n, _ := resOrd.RowsAffected(); return n }() != 1 {
		http.Error(w, "注文の交換更新に失敗しました", 409)
		return
	}

	var targetName string
	_ = tx.QueryRow("SELECT name FROM products WHERE id = ?", targetProdID).Scan(&targetName)
	addNotification(tx, userID, "商品交換が承認されました", fmt.Sprintf("注文番号 %s の「%s」への交換が承認・発送されました。", gid, targetName))

	if err := tx.Commit(); err != nil {
		http.Error(w, "確定失敗", 500)
		return
	}
	writeJSON(w, 200, map[string]string{"message": "交換を承認しました"})
}

func adminExchangeRejectHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	if !sameOrigin(w, r) {
		return
	}
	orderID, ok := readOrderID(w, r)
	if !ok {
		return
	}
	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "Transaction error", 500)
		return
	}
	defer tx.Rollback()
	var userID int64
	var gid string
	_ = tx.QueryRow("SELECT COALESCE(user_id, 0), order_group_id FROM orders WHERE id = ?", orderID).Scan(&userID, &gid)

	res, err := tx.Exec("UPDATE orders SET shipping_status = '交換却下', exchange_status = '交換却下' WHERE id = ? AND shipping_status = '交換申請中'", orderID)
	if err != nil {
		http.Error(w, "交換却下失敗", 500)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		http.Error(w, "交換申請中の注文のみ却下できます", 409)
		return
	}
	addNotification(tx, userID, "交換申請が却下されました", fmt.Sprintf("注文番号 %s の交換申請は承認されませんでした。", gid))
	if err := tx.Commit(); err != nil {
		http.Error(w, "確定失敗", 500)
		return
	}
	writeJSON(w, 200, map[string]string{"message": "交換を却下しました"})
}

func noCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

// ===== 管理者用クーポン・割引管理 =====
func adminCouponsHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		rows, err := db.Query("SELECT code, discount_type, discount_value, min_amount, expires_at, is_active FROM coupons ORDER BY code")
		if err != nil {
			http.Error(w, "クーポン一覧取得失敗", 500)
			return
		}
		defer rows.Close()
		type CouponItem struct {
			Code          string `json:"code"`
			DiscountType  string `json:"discount_type"`
			DiscountValue int    `json:"discount_value"`
			MinAmount     int    `json:"min_amount"`
			ExpiresAt     string `json:"expires_at"`
			IsActive      int    `json:"is_active"`
		}
		list := []CouponItem{}
		for rows.Next() {
			var c CouponItem
			if err := rows.Scan(&c.Code, &c.DiscountType, &c.DiscountValue, &c.MinAmount, &c.ExpiresAt, &c.IsActive); err == nil {
				list = append(list, c)
			}
		}
		writeJSON(w, 200, list)

	case http.MethodPost:
		if !sameOrigin(w, r) {
			return
		}
		var req struct {
			Code          string `json:"code"`
			DiscountType  string `json:"discount_type"`
			DiscountValue int    `json:"discount_value"`
			MinAmount     int    `json:"min_amount"`
			ExpiresAt     string `json:"expires_at"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid JSON", 400)
			return
		}
		code := strings.ToUpper(strings.TrimSpace(req.Code))
		if code == "" || len(code) > 30 {
			http.Error(w, "クーポンコードは1〜30文字で入力してください", 400)
			return
		}
		if req.DiscountType != "percent" && req.DiscountType != "fixed" {
			http.Error(w, "割引種別が不正です", 400)
			return
		}
		if req.DiscountValue <= 0 || (req.DiscountType == "percent" && req.DiscountValue > 90) {
			http.Error(w, "割引値が不正です（%は1〜90まで）", 400)
			return
		}
		if strings.TrimSpace(req.ExpiresAt) == "" {
			req.ExpiresAt = "2099-12-31"
		}
		_, err := db.Exec(`INSERT INTO coupons (code, discount_type, discount_value, min_amount, expires_at, is_active)
			VALUES (?, ?, ?, ?, ?, 1)
			ON CONFLICT(code) DO UPDATE SET discount_type=excluded.discount_type, discount_value=excluded.discount_value,
			min_amount=excluded.min_amount, expires_at=excluded.expires_at, is_active=1`,
			code, req.DiscountType, req.DiscountValue, req.MinAmount, strings.TrimSpace(req.ExpiresAt))
		if err != nil {
			http.Error(w, "クーポン登録失敗", 500)
			return
		}
		writeJSON(w, 201, map[string]string{"message": "クーポンを登録しました"})

	case http.MethodDelete:
		if !sameOrigin(w, r) {
			return
		}
		code := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("code")))
		if code == "" {
			http.Error(w, "codeが必要です", 400)
			return
		}
		_, _ = db.Exec("UPDATE coupons SET is_active = CASE WHEN is_active = 1 THEN 0 ELSE 1 END WHERE code = ?", code)
		writeJSON(w, 200, map[string]string{"message": "クーポンの有効/無効を切り替えました"})

	default:
		http.Error(w, "Method not allowed", 405)
	}
}
