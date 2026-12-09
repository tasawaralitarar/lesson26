let allProducts = [];
let wishlistIds = new Set();
let isAdminUser = false;

document.addEventListener("DOMContentLoaded", async () => {
    await checkUserRole();
    initFilters();
    await loadData();
    if (!isAdminUser) {
        renderRecentlyViewed();
    }
});

async function checkUserRole() {
    const status = document.getElementById("login-status");
    try {
        const res = await fetch("/api/me");
        if (!res.ok) {
            if (status) status.textContent = "現在ログインしていません";
            return;
        }
        const user = await res.json();
        isAdminUser = Boolean(user.is_admin);
        if (status) {
            status.textContent = isAdminUser
                ? `🛠️ 管理者：${user.username} さんがログイン中です（顧客画面プレビュー）`
                : `${user.username} さんがログイン中です`;
        }

        if (isAdminUser) {
            // Admin ke liye customer links (Cart, Orders, Address, Notifications, Wishlist) hata dein
            const nav = document.querySelector(".nav-links");
            if (nav) {
                nav.innerHTML = `
                    <a href="admin.html" class="nav-link">⚙️ 商品・割引管理</a>
                    <a href="shipping.html" class="nav-link">🚚 配送・返品・交換管理</a>
                    <a href="index.html" class="nav-link active">🏪 顧客画面プレビュー</a>
                `;
            }
            const wishCheck = document.getElementById("filter-wishlist");
            if (wishCheck && wishCheck.parentElement) {
                wishCheck.parentElement.style.display = "none";
            }
        }
    } catch {
        if (status) status.textContent = "";
    }
}

function initFilters() {
    document.getElementById("search-keyword").addEventListener("input", renderProducts);
    document.getElementById("filter-category").addEventListener("change", renderProducts);
    document.getElementById("filter-max-price").addEventListener("input", renderProducts);
    document.getElementById("sort-price").addEventListener("change", renderProducts);
    document.getElementById("filter-in-stock").addEventListener("change", renderProducts);
    document.getElementById("filter-wishlist").addEventListener("change", renderProducts);
    document.getElementById("reset-filters").addEventListener("click", () => {
        document.getElementById("search-keyword").value = "";
        document.getElementById("filter-category").value = "";
        document.getElementById("filter-max-price").value = "";
        document.getElementById("sort-price").value = "";
        document.getElementById("filter-in-stock").checked = false;
        document.getElementById("filter-wishlist").checked = false;
        renderProducts();
    });
}

async function loadData() {
    if (isAdminUser) {
        await fetchProducts();
    } else {
        await Promise.all([fetchProducts(), fetchWishlist(), updateUnreadBadge()]);
    }
    populateCategories();
    renderProducts();
}

async function updateUnreadBadge() {
    const link = document.getElementById("nav-notif");
    if (!link) return;
    try {
        const res = await fetch("/api/notifications");
        if (res.ok) {
            const data = await res.json();
            if (data.unread_count > 0) {
                link.textContent = `🔔 お知らせ (${data.unread_count})`;
            }
        }
    } catch {}
}

async function fetchWishlist() {
    try {
        const res = await fetch("/api/wishlist");
        if (res.ok) {
            const data = await res.json();
            wishlistIds = new Set(data.product_ids || []);
        }
    } catch {
        wishlistIds = new Set();
    }
}

async function fetchProducts() {
    try {
        const response = await fetch("/api/products");
        if (!response.ok) throw new Error("取得失敗");
        allProducts = await response.json();
    } catch (error) {
        console.error("Error fetching products:", error);
        document.getElementById("product-list").innerText = "商品の取得に失敗しました。";
    }
}

function populateCategories() {
    const select = document.getElementById("filter-category");
    const current = select.value;
    const categories = [...new Set(allProducts.map(p => (p.category || "").trim()).filter(Boolean))];
    select.innerHTML = '<option value="">すべてのカテゴリ</option>';
    categories.forEach(cat => {
        const opt = document.createElement("option");
        opt.value = cat;
        opt.textContent = cat;
        select.appendChild(opt);
    });
    if (categories.includes(current)) {
        select.value = current;
    }
}

function renderProducts() {
    const listDiv = document.getElementById("product-list");
    const keyword = document.getElementById("search-keyword").value.trim().toLowerCase();
    const category = document.getElementById("filter-category").value;
    const maxPriceRaw = document.getElementById("filter-max-price").value;
    const maxPrice = maxPriceRaw !== "" ? parseInt(maxPriceRaw, 10) : null;
    const sortOrder = document.getElementById("sort-price").value;
    const inStockOnly = document.getElementById("filter-in-stock").checked;
    const wishlistOnly = !isAdminUser && document.getElementById("filter-wishlist").checked;

    let filtered = allProducts.filter(p => {
        if (keyword && !p.name.toLowerCase().includes(keyword)) return false;
        if (category && (p.category || "") !== category) return false;
        if (maxPrice !== null && !Number.isNaN(maxPrice) && p.price > maxPrice) return false;
        if (inStockOnly && !(p.stock > 0)) return false;
        if (wishlistOnly && !wishlistIds.has(p.id)) return false;
        return true;
    });

    if (sortOrder === "asc") {
        filtered = [...filtered].sort((a, b) => a.price - b.price);
    } else if (sortOrder === "desc") {
        filtered = [...filtered].sort((a, b) => b.price - a.price);
    }

    listDiv.innerHTML = "";
    if (filtered.length === 0) {
        listDiv.innerHTML = "<p>該当する商品がありません。</p>";
        return;
    }

    filtered.forEach(product => {
        const card = document.createElement("div");
        card.className = product.image ? "product-card has-image" : "product-card";
        const isWished = wishlistIds.has(product.id);
        const imageHtml = product.image
            ? `<a href="detail.html?id=${product.id}"><img class="product-img" src="${escapeHtml(product.image)}" alt="${escapeHtml(product.name)}" loading="lazy"></a>`
            : "";
        const categoryHtml = product.category
            ? `<div class="category-badge">${escapeHtml(product.category)}</div>`
            : "";
        const wishBtnHtml = isAdminUser
            ? ""
            : `<button type="button" class="wish-btn ${isWished ? "wished" : ""}" onclick="toggleWishlist(${product.id})" title="ほしい物リスト">
                    ${isWished ? "❤️ 保存済み" : "🤍 ほしい物"}
               </button>`;
        const ratingHtml = product.review_count > 0
            ? `<div class="rating-summary">★ ${product.avg_rating.toFixed(1)} (${product.review_count}件)</div>`
            : `<div class="rating-summary muted">レビューなし</div>`;

        const bottomActionHtml = isAdminUser
            ? `<div class="order-form"><a href="admin.html" class="btn-sm btn-ghost" style="text-align:center; width:100%; text-decoration:none;">⚙️ 管理画面で在庫・価格を編集</a></div>`
            : `<div class="order-form">
                <label for="qty-${product.id}">数量:</label>
                <input type="number" id="qty-${product.id}" value="1" min="1" ${product.stock > 0 ? "" : "disabled"}>
                <button onclick="orderProduct(${product.id})" ${product.stock > 0 ? "" : "disabled"}>注文する</button>
               </div>`;

        card.innerHTML = `
            ${imageHtml}
            <div class="card-top-row">
                ${categoryHtml}
                ${wishBtnHtml}
            </div>
            <div class="product-title">
                <a href="detail.html?id=${product.id}">${escapeHtml(product.name)}</a>
            </div>
            ${ratingHtml}
            <div class="price">¥${product.price.toLocaleString()}</div>
            <div class="stock ${product.stock > 0 ? "" : "out-of-stock"}">${product.stock > 0 ? "在庫: " + product.stock + "個" : "在庫なし"}</div>
            ${bottomActionHtml}
        `;
        listDiv.appendChild(card);
    });
}

async function toggleWishlist(productId) {
    const isWished = wishlistIds.has(productId);
    try {
        if (isWished) {
            const res = await fetch(`/api/wishlist?product_id=${productId}`, { method: "DELETE" });
            if (res.status === 401) { window.location.href = "login.html"; return; }
            if (!res.ok) throw new Error(await res.text());
            wishlistIds.delete(productId);
        } else {
            const res = await fetch("/api/wishlist", {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify({ product_id: productId })
            });
            if (res.status === 401) { window.location.href = "login.html"; return; }
            if (!res.ok) throw new Error(await res.text());
            wishlistIds.add(productId);
        }
        renderProducts();
    } catch (error) {
        alert(error.message || "ほしい物リストの更新に失敗しました。");
    }
}

function renderRecentlyViewed() {
    const section = document.getElementById("recent-section");
    const list = document.getElementById("recent-list");
    if (!section || !list) return;
    const recent = JSON.parse(localStorage.getItem("recently_viewed") || "[]");
    if (!recent.length) {
        section.hidden = true;
        return;
    }
    section.hidden = false;
    list.innerHTML = "";
    recent.forEach(item => {
        const card = document.createElement("a");
        card.href = `detail.html?id=${item.id}`;
        card.className = "recent-card";
        card.innerHTML = `
            ${item.image ? `<img src="${escapeHtml(item.image)}" alt="${escapeHtml(item.name)}">` : `<div class="recent-no-img">🛍️</div>`}
            <div class="recent-name">${escapeHtml(item.name)}</div>
            <div class="recent-price">¥${Number(item.price).toLocaleString()}</div>
        `;
        list.appendChild(card);
    });
}

function orderProduct(productId) {
    const qtyInput = document.getElementById(`qty-${productId}`);
    const quantity = parseInt(qtyInput.value, 10);
    if (isNaN(quantity) || quantity <= 0) {
        alert("正当な数量を入力してください。");
        return;
    }
    fetch("/api/orders", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ product_id: productId, quantity: quantity })
    })
    .then(async response => {
        if (!response.ok) {
            const text = (await response.text()).trim();
            throw new Error(text || "注文処理に失敗しました。");
        }
        return response.json();
    })
    .then(data => {
        if (!Number.isSafeInteger(data.id) || data.id <= 0) throw new Error("注文IDを取得できませんでした。");
        window.location.href = `payment.html?orders=${data.id}`;
    })
    .catch(error => {
        console.error("Error creating order:", error);
        alert(error.message || "注文に失敗しました。");
    });
}

function escapeHtml(str) {
    if (!str) return "";
    return str.replace(/[&<>"']/g, function(m) {
        return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[m];
    });
}