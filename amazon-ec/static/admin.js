"use strict";

const MAX_IMAGES = 8;
let editingId = null;
let currentImageFilenames = [];
let allAdminProducts = [];
const byId = id => document.getElementById(id);

function showMessage(text, isError = false) {
    const el = byId("message");
    el.textContent = text;
    el.className = isError ? "error" : "";
}

async function api(path, options = {}) {
    const res = await fetch(path, { credentials: "same-origin", ...options });
    if (!res.ok) throw new Error((await res.text()).trim() || `HTTP ${res.status}`);
    return res.json();
}

function renderImagePreview() {
    const box = byId("image-preview");
    box.replaceChildren();
    if (!currentImageFilenames.length) {
        box.textContent = "画像なし";
        byId("clear-image").hidden = true;
        return;
    }
    byId("clear-image").hidden = false;
    currentImageFilenames.forEach((fn, idx) => {
        const item = document.createElement("div");
        item.className = "preview-item";
        const img = document.createElement("img");
        img.src = `/uploads/${fn}`;
        img.alt = `商品画像 ${idx + 1}`;
        const delBtn = document.createElement("button");
        delBtn.type = "button";
        delBtn.className = "preview-del-btn";
        delBtn.textContent = "×";
        delBtn.title = "この画像を削除";
        delBtn.addEventListener("click", () => {
            currentImageFilenames.splice(idx, 1);
            renderImagePreview();
        });
        item.appendChild(img);
        item.appendChild(delBtn);
        if (idx === 0) {
            const tag = document.createElement("span");
            tag.className = "preview-main-tag";
            tag.textContent = "メイン";
            item.appendChild(tag);
        }
        box.appendChild(item);
    });
}

function resetForm() {
    editingId = null;
    currentImageFilenames = [];
    byId("product-form").reset();
    byId("stock").value = 10;
    byId("form-title").textContent = "新しい商品を登録";
    byId("submit-btn").textContent = "登録する";
    byId("cancel-edit").hidden = true;
    renderImagePreview();
}

function startEdit(p) {
    editingId = p.id;
    byId("name").value = p.name;
    byId("price").value = p.price;
    byId("stock").value = p.stock;
    byId("category").value = p.category || "";
    byId("description").value = p.description || "";
    currentImageFilenames = Array.isArray(p.image_filenames) && p.image_filenames.length
        ? [...p.image_filenames]
        : (p.image_filename ? [p.image_filename] : []);
    byId("image-file").value = "";
    byId("form-title").textContent = `ID:${p.id}「${p.name}」を編集`;
    byId("submit-btn").textContent = "変更を保存";
    byId("cancel-edit").hidden = false;
    renderImagePreview();
    byId("form-title").scrollIntoView({ behavior: "smooth" });
}

function actionBtn(label, className, onClick) {
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = `btn-sm ${className}`;
    btn.textContent = label;
    btn.addEventListener("click", onClick);
    return btn;
}

function renderLowStockList() {
    const container = byId("low-stock-list");
    const limit = parseInt(byId("low-stock-limit").value, 10);
    const threshold = Number.isNaN(limit) ? 5 : limit;
    const lowItems = allAdminProducts.filter(p => p.is_active === 1 && p.stock <= threshold);

    container.replaceChildren();
    if (!lowItems.length) {
        const p = document.createElement("p");
        p.textContent = `在庫が ${threshold} 個以下の公開商品はありません。`;
        container.appendChild(p);
        return;
    }

    const table = document.createElement("table");
    table.className = "admin-table";
    table.innerHTML = `<thead><tr><th>ID</th><th>商品名</th><th>カテゴリ</th><th class="num">現在在庫</th><th>操作</th></tr></thead>`;
    const tbody = document.createElement("tbody");
    for (const p of lowItems) {
        const tr = document.createElement("tr");
        tr.innerHTML = `<td>${p.id}</td><td class="name-cell">${escapeHtml(p.name)}</td><td>${escapeHtml(p.category || "未設定")}</td><td class="num low-stock-num">${p.stock}個</td>`;
        const ops = document.createElement("td");
        ops.appendChild(actionBtn("在庫補充・編集", "btn-ghost", () => startEdit(p)));
        tr.appendChild(ops);
        tbody.appendChild(tr);
    }
    table.appendChild(tbody);
    container.appendChild(table);
}

function renderProducts(products) {
    allAdminProducts = products;
    renderLowStockList();

    const tbody = byId("admin-products");
    tbody.replaceChildren();
    for (const p of products) {
        const tr = document.createElement("tr");
        if (!p.is_active) tr.className = "row-hidden";

        const thumbCell = document.createElement("td");
        thumbCell.className = "thumb-cell";
        if (p.image) {
            const img = document.createElement("img");
            img.src = p.image;
            img.alt = p.name;
            img.className = "thumb";
            thumbCell.appendChild(img);
        } else {
            const span = document.createElement("span");
            span.className = "thumb";
            span.textContent = "🛍️";
            thumbCell.appendChild(span);
        }

        const ops = document.createElement("td");
        ops.className = "ops";
        ops.appendChild(actionBtn("編集", "btn-ghost", () => startEdit(p)));

        // ワンクリック在庫切れ（在庫0）ボタン
        if (p.is_active && p.stock > 0) {
            ops.appendChild(actionBtn("在庫切れにする", "btn-ghost", async () => {
                if (!confirm(`「${p.name}」の在庫を0（在庫切れ）にしますか？`)) return;
                await api(`/api/admin/product?id=${p.id}`, {
                    method: "PUT",
                    headers: { "Content-Type": "application/json" },
                    body: JSON.stringify({ stock: 0 })
                });
                showMessage(`「${p.name}」を在庫切れにしました。`);
                await load();
            }));
        }

        if (p.is_active) {
            ops.appendChild(actionBtn("非表示", "btn-danger", async () => {
                if (!confirm(`「${p.name}」を非表示にしますか？`)) return;
                try {
                    await api(`/api/admin/product?id=${p.id}`, { method: "DELETE" });
                    if (editingId === p.id) resetForm();
                    showMessage("商品を非表示にしました。");
                    await load();
                } catch (e) { showMessage(e.message, true); }
            }));
        }

        const badge = `<span class="badge ${p.is_active ? "badge-on" : "badge-off"}">${p.is_active ? "公開中" : "非表示"}</span>`;
        const stockText = p.stock > 0 ? `${p.stock}個` : `<span class="low-stock-num">0個（在庫切れ）</span>`;
        tr.append(
            cell(p.id),
            thumbCell,
            cell(p.name, "name-cell"),
            cell(p.category || "－"),
            cell(`¥${p.price.toLocaleString()}`, "num"),
            htmlCell(stockText, "num"),
            htmlCell(badge),
            ops
        );
        tbody.appendChild(tr);
    }
}

async function loadCoupons() {
    try {
        const list = await api("/api/admin/coupons");
        const tbody = byId("admin-coupons");
        tbody.replaceChildren();
        for (const c of list) {
            const tr = document.createElement("tr");
            const desc = c.discount_type === "percent" ? `${c.discount_value}% OFF` : `¥${c.discount_value.toLocaleString()} OFF`;
            const badge = `<span class="badge ${c.is_active ? "badge-on" : "badge-off"}">${c.is_active ? "有効" : "停止中"}</span>`;
            const ops = document.createElement("td");
            ops.appendChild(actionBtn(c.is_active ? "停止する" : "有効にする", "btn-ghost", async () => {
                await api(`/api/admin/coupons?code=${encodeURIComponent(c.code)}`, { method: "DELETE" });
                await loadCoupons();
            }));
            tr.append(
                cell(c.code, "name-cell"),
                cell(desc),
                cell(`¥${c.min_amount.toLocaleString()}以上`, "num"),
                cell(c.expires_at),
                htmlCell(badge),
                ops
            );
            tbody.appendChild(tr);
        }
    } catch {}
}

function cell(text, className = "") {
    const td = document.createElement("td");
    if (className) td.className = className;
    td.textContent = text;
    return td;
}

function htmlCell(html, className = "") {
    const td = document.createElement("td");
    if (className) td.className = className;
    td.innerHTML = html;
    return td;
}

function escapeHtml(str) {
    if (!str) return "";
    return String(str).replace(/[&<>"']/g, m => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[m]));
}

async function load() {
    const [products] = await Promise.all([api("/api/admin/products"), loadCoupons()]);
    renderProducts(products);
}

byId("low-stock-limit").addEventListener("input", renderLowStockList);

byId("image-file").addEventListener("change", async e => {
    const files = Array.from(e.target.files || []);
    if (!files.length) return;
    if (currentImageFilenames.length + files.length > MAX_IMAGES) {
        showMessage(`画像は最大${MAX_IMAGES}枚まで登録できます。`, true);
        e.target.value = "";
        return;
    }
    try {
        for (const file of files) {
            const fd = new FormData();
            fd.append("image", file);
            const data = await api("/api/admin/upload", { method: "POST", body: fd });
            currentImageFilenames.push(data.filename);
        }
        renderImagePreview();
        showMessage(`画像をアップロードしました（合計${currentImageFilenames.length}枚）。`);
    } catch (err) {
        showMessage(err.message, true);
    } finally {
        e.target.value = "";
    }
});

byId("clear-image").addEventListener("click", () => {
    currentImageFilenames = [];
    byId("image-file").value = "";
    renderImagePreview();
});

byId("cancel-edit").addEventListener("click", resetForm);

byId("product-form").addEventListener("submit", async e => {
    e.preventDefault();
    const payload = {
        name: byId("name").value.trim(),
        price: Number(byId("price").value),
        stock: Number(byId("stock").value),
        category: byId("category").value.trim(),
        description: byId("description").value.trim(),
        image_filenames: currentImageFilenames
    };
    try {
        const isEdit = editingId !== null;
        await api(isEdit ? `/api/admin/product?id=${editingId}` : "/api/admin/products", {
            method: isEdit ? "PUT" : "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(payload)
        });
        showMessage(isEdit ? "商品を変更しました。" : "商品を登録しました。");
        resetForm();
        await load();
    } catch (err) { showMessage(err.message, true); }
});

byId("coupon-form").addEventListener("submit", async e => {
    e.preventDefault();
    try {
        await api("/api/admin/coupons", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
                code: byId("cp-code").value,
                discount_type: byId("cp-type").value,
                discount_value: Number(byId("cp-val").value),
                min_amount: Number(byId("cp-min").value),
                expires_at: byId("cp-exp").value
            })
        });
        byId("coupon-form").reset();
        byId("cp-exp").value = "2099-12-31";
        showMessage("クーポンを発行しました。");
        await loadCoupons();
    } catch (err) {
        showMessage(err.message, true);
    }
});

(async () => {
    try {
        const me = await api("/api/me");
        if (!me.is_admin) throw new Error("管理者権限がありません");
        byId("admin-content").hidden = false;
        showMessage(`管理者：${me.username}`);
        await load();
    } catch (e) { showMessage(e.message, true); }
})();