---
name: schedule
when: 時刻を指定して人を呼ぶ、毎朝・毎日・毎週・毎月・毎年の定期、天気の定期連絡、予約の一覧・変更・取り消し
---

「21時に呼ぶ」「明日の朝8時にリマインド」「毎朝7時に天気を知らせて」「毎週月曜9時」「毎月1日」「毎年12月24日」は schedule。秒や分後の短い声かけは remind。一覧はこのチャンネルの予約を全部見せる。変更と取り消しは、作った人かオーナーだけ。repeat は none, daily, weekly, monthly, yearly。時刻は time。曜日は weekdays。毎月は day_of_month、毎年は month も渡す。天気なら kind=weather と places と condition（always, rain, warning）。豪雨や大雨の警報は warning。add は保存しない。返った確認文をそのまま読み、相手が同意したら action=confirm、断ったら action=discard。確認前の原文を、時間になったときの台詞として繰り返さない。
