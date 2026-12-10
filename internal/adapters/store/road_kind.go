package store

import "fmt"

// jamNow is the platform's test of a traffic message of the type
// abnormalTraffic over its payload p at the instant at (its road read's
// jam_record): a queue the publisher states active whose own words do not
// say it has cleared, its version no older than six hours. A message of
// that type that is no such record is read as roadworks when its words say
// works (worksText), as a restriction else (now.EventOf).
func jamNow(p, at string) string {
	return fmt.Sprintf(`(
    jsonb_path_exists(%[1]s, '$.situationRecord[*] ? (@.abnormalTrafficType[*]."#text" like_regex "^(stationaryTraffic|queuingTraffic|slowTraffic|heavyTraffic)$" && @.validity[*].validityStatus[*]."#text" == "active")')
    and not (coalesce(jsonb_path_query_first(%[1]s, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}', '') ~* '(besteht nicht mehr|beseitigt|geräumt|wieder (frei|offen|in Betrieb|in Kraft|befahrbar|verfügbar|planmäßig)|normalisiert|aufgehoben|beendet|nicht mehr zu rechnen|kein Zeitverlust mehr|keine Verkehrsbehinderung mehr|störungsfreier Verkehr|gebessert|verbessert|repariert)' and coalesce(jsonb_path_query_first(%[1]s, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}', '') !~* '(stau|stockend|zähfließend|dichter verkehr)')
    and coalesce(
      (select case when x.vt is not null and pg_input_is_valid(x.vt, 'timestamptz') then x.vt::timestamptz end
         from (select jsonb_path_query_first(%[1]s, '$.situationVersionTime."#text"') #>> '{}' as vt) x),
      e.first_seen_at) >= %[2]s - make_interval(secs => 21600))`, p, at)
}

// worksText is whether the description of the payload p speaks of works,
// the platform's works_text.
func worksText(p string) string {
	return fmt.Sprintf(`coalesce(jsonb_path_query_first(%[1]s, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}', '') ~* '(baustelle|bauarbeiten|arbeitsstelle|sanierung|instandsetzung|baumaßnahme|baumassnahme)'`, p)
}
