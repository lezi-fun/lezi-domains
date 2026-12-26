package handler

import (
	"fmt"
	"strings"

	"opendomain/internal/models"
)

// couponRenewalError 禁止新注册优惠码被续费反复叠加。
// MEETLEZIDOMAIN（2026-12-26 子沐决定）：仅限新注册，续费一律不可用；
// 新注册路径不调用本函数，优惠码仍可用到其自身到期（2026-12-27 12:06 CST）。
// 其他优惠码（含 NOXCPN 的 10 年续费）不受影响，仍走 couponScopeError。
func couponRenewalError(coupon *models.Coupon) error {
	if coupon == nil {
		return nil
	}
	return couponCodeRenewalError(&coupon.Code)
}

// couponCodeRenewalError 同 couponRenewalError，按订单上保存的优惠码判断，
// 用于拦截部署前已创建、尚未付款的续费订单在发起支付/免费完成时绕过。
func couponCodeRenewalError(code *string) error {
	if code == nil || !strings.EqualFold(strings.TrimSpace(*code), "MEETLEZIDOMAIN") {
		return nil
	}
	return fmt.Errorf("优惠码 MEETLEZIDOMAIN 仅限新注册使用，不能用于域名续费叠加")
}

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
