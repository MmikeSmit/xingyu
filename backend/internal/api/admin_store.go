package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"shier-cdk/internal/store"
)

var (
	storeSessionMu     sync.Mutex
	storeSessionCookie string
)

func getStoreAdminConfig() (string, string) {
	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("STORE_ADMIN_URL")), "/")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:14187"
	}
	password := strings.TrimSpace(os.Getenv("STORE_ADMIN_PASSWORD"))
	return baseURL, password
}

func loginStoreAdminLocked(client *http.Client, baseURL, password string) (string, error) {
	if password == "" {
		return "", fmt.Errorf("未配置 STORE_ADMIN_PASSWORD 环境变量")
	}
	body, _ := json.Marshal(map[string]string{"password": password})
	req, err := http.NewRequest(http.MethodPost, baseURL+"/api/admin/login", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Origin", baseURL)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("连接内网商城管理端失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("商城管理端鉴权失败 (%d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	for _, ck := range resp.Cookies() {
		if ck.Name == "xy_management" && ck.Value != "" {
			return ck.Name + "=" + ck.Value, nil
		}
	}
	return "", fmt.Errorf("商城管理端未返回会话 Cookie")
}

func callStoreAdminAPI(method, path string, payload interface{}) (int, []byte, error) {
	baseURL, password := getStoreAdminConfig()
	client := &http.Client{Timeout: 8 * time.Second}

	storeSessionMu.Lock()
	cookie := storeSessionCookie
	if cookie == "" {
		ck, err := loginStoreAdminLocked(client, baseURL, password)
		if err != nil {
			storeSessionMu.Unlock()
			return 0, nil, err
		}
		cookie = ck
		storeSessionCookie = ck
	}
	storeSessionMu.Unlock()

	doOnce := func(sessionCk string) (int, []byte, error) {
		var bodyReader io.Reader
		if payload != nil {
			b, err := json.Marshal(payload)
			if err != nil {
				return 0, nil, err
			}
			bodyReader = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, baseURL+path, bodyReader)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Origin", baseURL)
		req.Header.Set("Cookie", sessionCk)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		return resp.StatusCode, raw, err
	}

	status, raw, err := doOnce(cookie)
	if err != nil {
		return 0, nil, err
	}
	if status == http.StatusUnauthorized {
		storeSessionMu.Lock()
		ck, loginErr := loginStoreAdminLocked(client, baseURL, password)
		if loginErr != nil {
			storeSessionCookie = ""
			storeSessionMu.Unlock()
			return 0, nil, loginErr
		}
		storeSessionCookie = ck
		storeSessionMu.Unlock()
		return doOnce(ck)
	}
	return status, raw, nil
}

func syncStoreRetailPriceBySKUCode(skuCode string, retailPriceCNY float64, referenceCNY float64) bool {
	newPriceFen := int(math.Round(retailPriceCNY * 100))
	newRefFen := int(math.Round(referenceCNY * 100))
	if strings.TrimSpace(skuCode) == "" || newPriceFen <= 0 {
		return false
	}
	status, raw, err := callStoreAdminAPI(http.MethodGet, "/api/admin/refresh", nil)
	if err != nil || status != http.StatusOK {
		return false
	}
	var catalogResp struct {
		Products []struct {
			ID        int    `json:"id"`
			SKUCode   string `json:"skuCode"`
			Price     int    `json:"price"`
			Reference int    `json:"reference"`
			Visible   bool   `json:"visible"`
			Version   int    `json:"version"`
		} `json:"products"`
	}
	if json.Unmarshal(raw, &catalogResp) != nil {
		return false
	}
	synced := false
	for _, p := range catalogResp.Products {
		if p.SKUCode != skuCode || p.Price == newPriceFen {
			continue
		}
		payload := map[string]interface{}{
			"id":      p.ID,
			"price":   newPriceFen,
			"visible": p.Visible,
			"version": p.Version,
		}
		if p.Visible && p.Reference > 0 && newPriceFen < p.Reference {
			if newRefFen <= 0 || newPriceFen < newRefFen {
				continue
			}
			payload["reference"] = newRefFen
		}
		st, _, uErr := callStoreAdminAPI(http.MethodPost, "/api/admin/update", payload)
		if uErr == nil && st >= 200 && st < 300 {
			synced = true
		}
	}
	return synced
}

func syncCostTablePriceFromStore(s *ServerDeps, skuCode string, priceFen int) {
	if strings.TrimSpace(skuCode) == "" || priceFen <= 0 {
		return
	}
	s.DB.Model(&store.CostPlanConfig{}).Where("sku_code = ?", strings.TrimSpace(skuCode)).
		Update("retail_price_cny", float64(priceFen)/100.0)
}

func (s *ServerDeps) HandleAdminListStoreProducts(c *gin.Context) {
	force := c.Query("refresh") == "1"
	apiPath := "/api/admin/products"
	if force {
		apiPath = "/api/admin/refresh"
	}
	status, raw, err := callStoreAdminAPI(http.MethodGet, apiPath, nil)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"message": err.Error()})
		return
	}
	c.Data(status, "application/json; charset=utf-8", raw)
}

func (s *ServerDeps) HandleAdminStoreSKUPresets(c *gin.Context) {
	type presetOption struct {
		SKUCode   string `json:"sku_code"`
		Product   string `json:"product"`
		PlanType  string `json:"plan_type"`
		PlanLabel string `json:"plan_label"`
		Region    string `json:"region"`
	}
	orderedKeys := []string{
		"plus-ph", "pro_5x-cl", "pro_20x-ph", "pro_50x-cl", "pro_20x_renew-ph", "go-eg",
		"claude_pro-us", "claude_max_5x-us", "claude_max_20x-us",
		"gemini-pro",
	}
	list := make([]presetOption, 0, len(orderedKeys))
	for _, k := range orderedKeys {
		if p, ok := skuPresetCatalog[k]; ok {
			list = append(list, presetOption{
				SKUCode:   k,
				Product:   p.Product,
				PlanType:  p.PlanType,
				PlanLabel: p.PlanLabel,
				Region:    p.Region,
			})
		}
	}
	c.JSON(http.StatusOK, gin.H{"presets": list})
}

func (s *ServerDeps) HandleAdminUpsertStoreProduct(c *gin.Context) {
	var req map[string]interface{}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "请求格式错误"})
		return
	}
	status, raw, err := callStoreAdminAPI(http.MethodPost, "/api/admin/product-upsert", req)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"message": err.Error()})
		return
	}
	if status >= 200 && status < 300 {
		skuCode, _ := req["skuCode"].(string)
		brand, _ := req["brand"].(string)
		plan, _ := req["plan"].(string)
		if priceFloat, ok := req["price"].(float64); ok && priceFloat > 0 {
			syncCostTablePriceFromStore(s, skuCode, int(math.Round(priceFloat)))
		}
		// Automatically ensure matching CardSelectionRule is enabled if a preset product is added/enabled
		if preset, ok := skuPresetCatalog[strings.TrimSpace(skuCode)]; ok {
			s.DB.Model(&store.CardSelectionRule{}).Where("product = ?", preset.Product).Update("enabled", true)
		}
		s.DB.Create(&store.AuditLog{
			ActorType: "admin",
			ActorName: c.GetString("admin_username"),
			Action:    "STORE_PRODUCT_UPSERT",
			Target:    fmt.Sprintf("sku_code:%s", skuCode),
			ClientIP:  c.ClientIP(),
			Detail:    fmt.Sprintf("保存商城商品「%s %s」(关联核销规格: %s)", brand, plan, skuCode),
		})
	} else {
		var errObj map[string]interface{}
		if json.Unmarshal(raw, &errObj) == nil {
			if msg, ok := errObj["error"].(string); ok && msg != "" {
				c.JSON(status, gin.H{"message": msg})
				return
			}
		}
	}
	c.Data(status, "application/json; charset=utf-8", raw)
}

func (s *ServerDeps) HandleAdminDeleteStoreProduct(c *gin.Context) {
	var req struct {
		ID int `json:"id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.ID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"message": "无效的商品 ID"})
		return
	}
	status, raw, err := callStoreAdminAPI(http.MethodPost, "/api/admin/product-delete", req)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"message": err.Error()})
		return
	}
	if status >= 200 && status < 300 {
		s.DB.Create(&store.AuditLog{
			ActorType: "admin",
			ActorName: c.GetString("admin_username"),
			Action:    "STORE_PRODUCT_DELETE",
			Target:    fmt.Sprintf("sku:%d", req.ID),
			ClientIP:  c.ClientIP(),
			Detail:    fmt.Sprintf("删除商城商品 #%d", req.ID),
		})
	} else {
		var errObj map[string]interface{}
		if json.Unmarshal(raw, &errObj) == nil {
			if msg, ok := errObj["error"].(string); ok && msg != "" {
				c.JSON(status, gin.H{"message": msg})
				return
			}
		}
	}
	c.Data(status, "application/json; charset=utf-8", raw)
}

func (s *ServerDeps) HandleAdminUpdateStoreProduct(c *gin.Context) {
	var req struct {
		ID       int  `json:"id"`
		Price    int  `json:"price"`
		Visible  bool `json:"visible"`
		Version  int  `json:"version"`
		Stock    *int `json:"stock"`
		HasStock bool `json:"has_stock"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.ID <= 0 || req.Price <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"message": "参数错误，请核对商品 ID 与售价（分）"})
		return
	}
	forwardPayload := map[string]interface{}{
		"id":      req.ID,
		"price":   req.Price,
		"visible": req.Visible,
		"version": req.Version,
	}
	if req.HasStock {
		if req.Stock == nil {
			forwardPayload["stock"] = nil
		} else {
			forwardPayload["stock"] = *req.Stock
		}
	}
	status, raw, err := callStoreAdminAPI(http.MethodPost, "/api/admin/update", forwardPayload)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"message": err.Error()})
		return
	}
	if status >= 200 && status < 300 {
		// Also sync retail price back to cost_plan_configs if a matching SKU exists
		if catSt, catRaw, cErr := callStoreAdminAPI(http.MethodGet, "/api/admin/products", nil); cErr == nil && catSt == http.StatusOK {
			var cr struct {
				Products []struct {
					ID      int    `json:"id"`
					SKUCode string `json:"skuCode"`
				} `json:"products"`
			}
			if json.Unmarshal(catRaw, &cr) == nil {
				for _, p := range cr.Products {
					if p.ID == req.ID && p.SKUCode != "" {
						syncCostTablePriceFromStore(s, p.SKUCode, req.Price)
						break
					}
				}
			}
		}
		actionLabel := "下架商品"
		if req.Visible {
			actionLabel = "更新商品"
		}
		stockNote := ""
		if req.HasStock {
			if req.Stock == nil {
				stockNote = ", 库存=不限"
			} else {
				stockNote = fmt.Sprintf(", 库存=%d张", *req.Stock)
			}
		}
		s.DB.Create(&store.AuditLog{
			ActorType: "admin",
			ActorName: c.GetString("admin_username"),
			Action:    "STORE_PRODUCT_UPDATE",
			Target:    fmt.Sprintf("sku:%d", req.ID),
			ClientIP:  c.ClientIP(),
			Detail:    fmt.Sprintf("%s #%d (售价: ¥%.2f, visible=%v%s)", actionLabel, req.ID, float64(req.Price)/100.0, req.Visible, stockNote),
		})
	} else {
		var errObj map[string]interface{}
		if json.Unmarshal(raw, &errObj) == nil {
			if msg, ok := errObj["error"].(string); ok && msg != "" {
				c.JSON(status, gin.H{"message": msg})
				return
			}
		}
	}
	c.Data(status, "application/json; charset=utf-8", raw)
}
