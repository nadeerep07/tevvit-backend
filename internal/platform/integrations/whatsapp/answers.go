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
			return "تم إرسال ردّك إلى المحل. سيتواصلون معك بخصوص الخطوة التالية."
		}
		return "Your answer has been sent to the shop. They will contact you about the next step."
	case ActionCancelRequest:
		if arabic {
			return "تم إرسال طلب الإلغاء إلى المحل. سيتواصلون معك للتأكيد."
		}
		return "Your cancellation request has been sent to the shop. They will contact you to confirm."
	}
	return ""
}

// AlreadyAnsweredAnswer tells a customer which answer stands after they tap a button again.
func AlreadyAnsweredAnswer(approved, staffTold, arabic bool) string {
	switch {
	case approved && staffTold && arabic:
		return "لقد وافقت على هذا السعر من قبل، لذلك لم يتغير شيء بعد. أبلغنا المحل بأنك تريد الرفض وسيتواصل معك."
	case approved && staffTold:
		return "You already approved this price, so nothing has changed yet. We have told the shop that you now want to decline, and they will contact you."
	case approved && arabic:
		return "لقد وافقت على هذا السعر من قبل. لا حاجة لأي إجراء آخر."
	case approved:
		return "You already approved this price. There is nothing more to do."
	case staffTold && arabic:
		return "لقد رفضت هذا السعر من قبل، لذلك لم يتغير شيء بعد. أبلغنا المحل بأنك تريد الموافقة الآن وسيتواصل معك."
	case staffTold:
		return "You declined this price before, so nothing has changed yet. We have told the shop that you now want to approve, and they will contact you."
	case arabic:
		return "لقد رفضت هذا السعر من قبل. سيتواصل معك المحل بخصوص الخطوة التالية."
	default:
		return "You already declined this price. The shop will contact you about the next step."
	}
}

// PriceChangedAnswer points a customer who tapped an older message to the newest price.
func PriceChangedAnswer(amount string, arabic bool) string {
	if arabic {
		return "أرسل المحل سعراً جديداً لاحقاً: " + amount + ". يرجى استخدام الأزرار في أحدث رسالة. قد تصل خلال دقيقة أو دقيقتين."
	}
	return "The shop has sent a newer price: " + amount + ". Please use the buttons in the newest message. It can take a minute or two to arrive."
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
