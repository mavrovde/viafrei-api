package roads

import (
	"slices"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// Who words a situation's headline.
const (
	HeadlineByPublisher = "publisher"
	HeadlineByViaFrei   = "viafrei"
)

// headlineLanguages are the languages headlineWords holds, in its order;
// the first is the language of every answered headline.
var headlineLanguages = [7]string{"de", "en", "ru", "bg", "uk", "ro", "tr"}

// headlineWord is one kind of traffic message in ViaFrei's own words, in
// the order of headlineLanguages.
type headlineWord [7]string

var (
	worksWord    = headlineWord{"Baustelle", "Roadworks", "Дорожные работы", "Ремонт на пътя", "Дорожні роботи", "Lucrări rutiere", "Yol çalışması"}
	accidentWord = headlineWord{"Unfall", "Accident", "ДТП", "Катастрофа", "ДТП", "Accident", "Kaza"}
	jamWord      = headlineWord{"Stau", "Traffic jam", "Пробка", "Задръстване", "Затор", "Ambuteiaj", "Trafik sıkışıklığı"}
	// neutralWord says a message of a type the table does not hold.
	neutralWord = headlineWord{"Verkehrsmeldung", "Traffic report", "Дорожное сообщение", "Пътно съобщение", "Дорожнє повідомлення", "Informație de trafic", "Trafik bildirimi"} //nolint:misspell // Romanian trafic
)

// headlineWords are ViaFrei's own words for the record types of the
// traffic-message exchange format, by the type in lower case: the one fixed
// table a message's headline is said from, never read from the publisher's
// text.
//
//nolint:misspell // Romanian trafic
var headlineWords = map[string]headlineWord{
	"maintenanceworks":                       worksWord,
	"constructionworks":                      worksWord,
	"roadworks":                              worksWord,
	"accident":                               accidentWord,
	"unfall":                                 accidentWord,
	"abnormaltraffic":                        {"Verkehrsbehinderung", "Traffic disruption", "Затруднение движения", "Затруднено движение", "Ускладнення руху", "Trafic îngreunat", "Trafik aksaması"},
	"roadorcarriagewayorlanemanagement":      {"Verkehrseinschränkung", "Traffic restriction", "Ограничение движения", "Ограничение на движението", "Обмеження руху", "Restricție de circulație", "Trafik kısıtlaması"},
	"reroutingmanagement":                    {"Umleitung", "Diversion", "Объезд", "Отклонение на движението", "Об'їзд", "Deviere", "Servis yolu"},
	"generalnetworkmanagement":               {"Verkehrslenkung", "Traffic management", "Управление движением", "Управление на движението", "Керування рухом", "Dirijarea traficului", "Trafik yönetimi"},
	"speedmanagement":                        {"Geschwindigkeitsregelung", "Speed control", "Регулирование скорости", "Регулиране на скоростта", "Регулювання швидкості", "Reglementarea vitezei", "Hız düzenlemesi"},
	"operatoraction":                         {"Verkehrsmaßnahme", "Traffic measure", "Мера по организации движения", "Мярка за движението", "Захід з організації руху", "Măsură de trafic", "Trafik önlemi"},
	"generalobstruction":                     {"Hindernis", "Obstruction", "Препятствие", "Препятствие", "Перешкода", "Obstacol", "Engel"},
	"vehicleobstruction":                     {"Behinderung durch Fahrzeug", "Obstruction by a vehicle", "Помеха из-за автомобиля", "Затруднение от превозно средство", "Перешкода через автомобіль", "Obstrucție cauzată de un vehicul", "Araç kaynaklı engel"},
	"animalpresenceobstruction":              {"Behinderung durch Tiere", "Obstruction by animals", "Помеха из-за животных", "Затруднение от животни", "Перешкода через тварин", "Obstrucție cauzată de animale", "Hayvan kaynaklı engel"},
	"environmentalobstruction":               {"Umweltbedingtes Hindernis", "Environmental obstruction", "Препятствие природного характера", "Препятствие от природен характер", "Перешкода природного характеру", "Obstacol de natură ambientală", "Çevresel engel"},
	"infrastructuredamageobstruction":        {"Schaden an der Infrastruktur", "Infrastructure damage", "Повреждение инфраструктуры", "Повреда на инфраструктурата", "Пошкодження інфраструктури", "Avarie la infrastructură", "Altyapı hasarı"},
	"equipmentorsystemfault":                 {"Technische Störung", "Technical fault", "Техническая неисправность", "Техническа неизправност", "Технічна несправність", "Defecțiune tehnică", "Teknik arıza"},
	"poorenvironmentconditions":              {"Widrige Umweltbedingungen", "Poor environmental conditions", "Неблагоприятные условия среды", "Неблагоприятни условия на средата", "Несприятливі умови середовища", "Condiții de mediu nefavorabile", "Olumsuz çevre koşulları"},
	"weatherrelatedroadconditions":           {"Witterungsbedingter Straßenzustand", "Weather-related road conditions", "Состояние дороги из-за погоды", "Състояние на пътя заради времето", "Стан дороги через погоду", "Starea drumului din cauza vremii", "Hava kaynaklı yol durumu"},
	"nonweatherrelatedroadconditions":        {"Straßenzustand", "Road conditions", "Состояние дороги", "Състояние на пътя", "Стан дороги", "Starea drumului", "Yol durumu"},
	"conditions":                             neutralWord,
	"generalinstructionormessagetoroadusers": {"Hinweis für Verkehrsteilnehmer", "Notice to road users", "Указание участникам движения", "Указание за участниците в движението", "Вказівка учасникам руху", "Anunț pentru participanții la trafic", "Yol kullanıcılarına bilgi"},
	"authorityoperation":                     {"Behördeneinsatz", "Authority operation", "Операция служб", "Операция на службите", "Операція служб", "Intervenție a autorităților", "Resmî makam operasyonu"},
	"publicevent":                            {"Veranstaltung", "Public event", "Массовое мероприятие", "Публично събитие", "Масовий захід", "Eveniment public", "Etkinlik"},
	"disturbanceactivity":                    {"Störaktion", "Disturbance", "Акция, мешающая движению", "Акция, затрудняваща движението", "Акція, що заважає руху", "Acțiune perturbatoare", "Trafiği aksatan eylem"},
	"carparks":                               {"Parkplatzinformation", "Parking information", "Информация о парковках", "Информация за паркинги", "Інформація про паркування", "Informații despre parcări", "Otopark bilgisi"},
	"transitinformation":                     {"Information zum öffentlichen Verkehr", "Public transport information", "Информация об общественном транспорте", "Информация за обществения транспорт", "Інформація про громадський транспорт", "Informații despre transportul public", "Toplu taşıma bilgisi"},
	"roadsideservicedisruption":              {"Eingeschränkte Dienste an der Strecke", "Roadside services disrupted", "Ограниченные услуги у дороги", "Ограничени услуги край пътя", "Обмежені послуги біля дороги", "Servicii rutiere limitate", "Yol kenarı hizmetlerinde aksama"},
	"straßensperrung":                        {"Straßensperrung", "Road closure", "Перекрытие дороги", "Затваряне на пътя", "Перекриття дороги", "Drum închis", "Yol kapatma"},
	"tunnelsperrung":                         {"Tunnelsperrung", "Tunnel closure", "Закрытие тоннеля", "Затваряне на тунел", "Закриття тунелю", "Tunel închis", "Tünel kapatma"},
	"brückensperrung":                        {"Brückensperrung", "Bridge closure", "Закрытие моста", "Затваряне на мост", "Закриття моста", "Pod închis", "Köprü kapatma"},
	"bombenfund":                             {"Bombenfund", "Unexploded bomb found", "Обнаружена бомба", "Открита бомба", "Виявлено бомбу", "Bombă descoperită", "Bomba bulundu"},
}

// wordOf is ViaFrei's own word for a message of a stored record type and
// kind: a jam's for abnormal traffic that is one; the neutral word for no
// type or one the table does not hold, never the type itself.
func wordOf(eventType *string, kind Kind) headlineWord {
	if eventType == nil {
		return neutralWord
	}
	t := strings.ToLower(*eventType)
	if t == "abnormaltraffic" && kind == KindJam {
		return jamWord
	}
	if w, ok := headlineWords[t]; ok {
		return w
	}
	return neutralWord
}

// ruledHeadlineFamilies are the families whose words stay as published and
// whose headline ViaFrei may word itself all the same (the data steward's
// ruling of 2026-12-22).
var ruledHeadlineFamilies = []string{"ald_14d", "roadworks_akd", "traffic_hamburg", "traffic_hannover", "traffic_sh"}

// mayWordHeadline reports whether ViaFrei may word the headline of a message
// of family: its licence permits an adaptation, or it is ruled for the
// headline alone. Any other, one the licence list does not hold among them,
// is answered with no headline. The credit it is shown under is the caller's
// to judge (provenance.Family.Edited).
func mayWordHeadline(family string) bool {
	return slices.Contains(ruledHeadlineFamilies, family) || translation.MayTranslate(family, nil)
}

// isMessage reports whether the situation of id is a traffic message, whose
// record type the store holds and no title: any that is neither the road
// operator's event nor a city's roadworks.
func isMessage(id string) bool {
	return !strings.HasPrefix(id, operatorEvent) && !strings.HasPrefix(id, cityWorksEvent)
}

// PublishedHeadline is the headline the publisher of a stored situation
// states: the stored one, or none (empty) where the store holds a record
// type or a list's name (eventType) for want of a title.
func PublishedHeadline(id, stored string, eventType *string) string {
	if isMessage(id) || eventType != nil && stored == *eventType {
		return ""
	}
	return stored
}

// HeadlineIn is a headline of ViaFrei's own in a language asked.
type HeadlineIn struct{ Lang, Text string }

// WordHeadline words the headline of a traffic message in ViaFrei's own word
// for its kind: German, and in lang beside it when the table holds lang. A
// message ViaFrei may not word has none. Any other situation keeps its
// publisher's.
func (s *Situation) WordHeadline(lang string) {
	if !isMessage(s.ID) {
		return
	}
	s.WithoutHeadline()
	if !mayWordHeadline(s.Family) {
		return
	}
	s.headWith(wordOf(s.Note.EventType, s.Kind), lang)
}

// kindWords are ViaFrei's own words by a situation's kind, for one whose
// publisher's title is left out; any other kind has the neutral word.
var kindWords = map[Kind]headlineWord{
	KindClosure:     headlineWords["straßensperrung"],
	KindRoadworks:   worksWord,
	KindJam:         jamWord,
	KindAccident:    accidentWord,
	KindRestriction: headlineWords["roadorcarriagewayorlanemanagement"],
}

func kindWord(k Kind) headlineWord {
	if w, ok := kindWords[k]; ok {
		return w
	}
	return neutralWord
}

// KindHeadline is ViaFrei's own German word for a kind.
func KindHeadline(k Kind) string { return kindWord(k)[0] }

// HeadByKind heads a situation whose publisher's title is left out (it
// carried a raw code, #105 B3) with ViaFrei's own word for its kind, in lang
// beside it as WordHeadline does.
func (s *Situation) HeadByKind(lang string) { s.headWith(kindWord(s.Kind), lang) }

// HeadedByKind reports whether its headline is HeadByKind's.
func (s *Situation) HeadedByKind() bool { return s.HeadlineBy == HeadlineByViaFrei && !isMessage(s.ID) }

func (s *Situation) headWith(w headlineWord, lang string) {
	s.Headline, s.HeadlineBy, s.HeadlineIn = w[0], HeadlineByViaFrei, nil
	if i := slices.Index(headlineLanguages[:], lang); i > 0 {
		s.HeadlineIn = &HeadlineIn{Lang: lang, Text: w[i]}
	}
}

// WithoutHeadline takes the headline out.
func (s *Situation) WithoutHeadline() { s.Headline, s.HeadlineBy, s.HeadlineIn = "", "", nil }
