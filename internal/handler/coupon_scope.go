package handler

import (
	"fmt"
	"strings"

	"opendomain/internal/models"
)

// couponScopeError 限定优惠码适用范围，防止大额码被用到无关后缀/年限。
// NOXCPN（Noxc 合作，2026-12-20）：仅 noxc.uk / v-1.top 的 10 年订单，
// 原价 100/年×10=1000，减 500 后 500 能量；终身价 1000 不叠加。
func couponScopeError(coupon *models.Coupon, rootDomain string, years int, isLifetime bool) error {
	if coupon == nil || !strings.EqualFold(coupon.Code, "NOXCPN") {
		return nil
	}
	if rootDomain != "noxc.uk" && rootDomain != "v-1.top" {
		return fmt.Errorf("优惠码 NOXCPN 仅适用于 noxc.uk / v-1.top")
	}
	if isLifetime || years != 10 {
		return fmt.Errorf("优惠码 NOXCPN 仅适用于 10 年订单（10 年 500 能量，终身 1000 能量不叠加）")
	}
	return nil
}
