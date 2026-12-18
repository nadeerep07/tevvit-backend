package whatsapp

import (
	"strings"
	"unicode"
)

// HasArabic reports whether s contains Arabic letters (used to answer in the button's language).
func HasArabic(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Arabic, r) {
			return true
		}
	}
	return false
}

// ButtonReplyAnswer is the short confirmation sent after a customer taps a button.
func ButtonReplyAnswer(action string, accepted, arabic bool) string {
	if !accepted {
		if arabic {
			return "عذراً، هذا الزر لم يعد صالحاً. يرجى التواصل مع المحل مباشرة."
		}
		return "Sorry, this button is no longer valid. Please contact the shop directly."
	}
	switch action {
	case ActionQuoteApprove:
		if arabic {
			return "✅ شكراً لك! تم إرسال موافقتك إلى المحل وسيبدأ العمل قريباً."
		}
		return "✅ Thank you! Your approval has been sent to the shop and they will go ahead."
	case ActionQuoteDecline:
		if arabic {
			return "تم إرسال ردّك إلى المحل. سيتواصلون معك بخصوص استلام جهازك."
		}
		return "Your answer has been sent to the shop. They will contact you about collecting your item."
	case ActionCancelRequest:
		if arabic {
			return "تم إرسال طلب الإلغاء إلى المحل. سيتواصلون معك للتأكيد."
		}
		return "Your cancellation request has been sent to the shop. They will contact you to confirm."
	}
	return ""
}

// TypedMessageAnswer is sent (at most once a day) when a customer types instead of using the
// buttons. Tevvit does not read or keep what they wrote, so it says so and points to the shop.
func TypedMessageAnswer(shop ShopContact) string {
	name := strings.TrimSpace(shop.Name)
	phone := strings.TrimSpace(shop.Phone)
	en := "This WhatsApp number only sends repair updates and can't read messages. Please use the buttons in our messages"
	ar := "هذا الرقم مخصص لإرسال تحديثات الإصلاح فقط ولا يمكنه قراءة الرسائل. يرجى استخدام الأزرار في رسائلنا"
	switch {
	case name != "" && phone != "":
		en += ", or contact " + name + " on " + phone + "."
		ar += "، أو التواصل مع " + name + " على الرقم " + phone + "."
	case name != "":
		en += ", or contact " + name + " directly."
		ar += "، أو التواصل مع " + name + " مباشرة."
	default:
		en += ", or contact the shop directly."
		ar += "، أو التواصل مع المحل مباشرة."
	}
	return en + "\n\n" + ar
}
