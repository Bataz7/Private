package bot

import (
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/omit"

	"clanbot/internal/store"
)

func intPtr(v int) *int { return &v }

func clanOpt(required bool, desc string) discord.ApplicationCommandOptionString {
	return discord.ApplicationCommandOptionString{Name: "clan", Description: desc, Required: required, Autocomplete: true}
}

func userOpt(desc string) discord.ApplicationCommandOptionUser {
	return discord.ApplicationCommandOptionUser{Name: "user", Description: desc, Required: true}
}

func periodOpt() discord.ApplicationCommandOptionString {
	choices := make([]discord.ApplicationCommandOptionChoiceString, 0, len(store.Periods))
	for _, p := range store.Periods {
		choices = append(choices, discord.ApplicationCommandOptionChoiceString{Name: p.Label(), Value: string(p)})
	}
	return discord.ApplicationCommandOptionString{Name: "period", Description: "الفترة (الافتراضي: آخر 7 أيام)", Choices: choices}
}

var guildOnly = []discord.InteractionContextType{discord.InteractionContextTypeGuild}

// Commands returns every slash command of the bot.
func Commands() []discord.ApplicationCommandCreate {
	managePerm := discord.PermissionManageGuild
	return []discord.ApplicationCommandCreate{
		discord.SlashCommandCreate{
			Name:        "clan",
			Description: "أوامر الكلانات",
			Contexts:    guildOnly,
			Options: []discord.ApplicationCommandOption{
				discord.ApplicationCommandOptionSubCommand{Name: "info", Description: "بطاقة الكلان: الأعضاء، التفاعل والترتيب",
					Options: []discord.ApplicationCommandOption{clanOpt(false, "الكلان (الافتراضي: كلانك)")}},
				discord.ApplicationCommandOptionSubCommand{Name: "list", Description: "كل كلانات السيرفر"},
				discord.ApplicationCommandOptionSubCommand{Name: "members", Description: "أعضاء الكلان ورتبهم وتفاعلهم",
					Options: []discord.ApplicationCommandOption{clanOpt(false, "الكلان (الافتراضي: كلانك)")}},
				discord.ApplicationCommandOptionSubCommand{Name: "apply", Description: "قدّم على كلان",
					Options: []discord.ApplicationCommandOption{clanOpt(false, "الكلان اللي تبي تقدم عليه")}},
				discord.ApplicationCommandOptionSubCommand{Name: "leave", Description: "اطلع من كلانك"},
				discord.ApplicationCommandOptionSubCommand{Name: "add", Description: "أضف عضو لكلانك (دعوة أو إضافة مباشرة)",
					Options: []discord.ApplicationCommandOption{userOpt("العضو")}},
				discord.ApplicationCommandOptionSubCommand{Name: "kick", Description: "اطرد عضو من الكلان",
					Options: []discord.ApplicationCommandOption{
						userOpt("العضو"),
						discord.ApplicationCommandOptionString{Name: "reason", Description: "السبب", MaxLength: intPtr(300)},
					}},
				discord.ApplicationCommandOptionSubCommand{Name: "promote", Description: "رقّي عضو رتبة وحدة",
					Options: []discord.ApplicationCommandOption{userOpt("العضو")}},
				discord.ApplicationCommandOptionSubCommand{Name: "demote", Description: "نزّل عضو رتبة وحدة",
					Options: []discord.ApplicationCommandOption{userOpt("العضو")}},
				discord.ApplicationCommandOptionSubCommand{Name: "setrank", Description: "حط رتبة محددة لعضو",
					Options: []discord.ApplicationCommandOption{
						userOpt("العضو"),
						discord.ApplicationCommandOptionString{Name: "rank", Description: "الرتبة", Required: true, Autocomplete: true},
					}},
				discord.ApplicationCommandOptionSubCommand{Name: "transfer", Description: "انقل قيادة الكلان لعضو ثاني",
					Options: []discord.ApplicationCommandOption{userOpt("القائد الجديد"), clanOpt(false, "للمسؤولين: الكلان")}},
				discord.ApplicationCommandOptionSubCommand{Name: "inactive", Description: "الأعضاء الأقل تفاعلاً في كلانك",
					Options: []discord.ApplicationCommandOption{
						discord.ApplicationCommandOptionInt{Name: "days", Description: "عدد الأيام (افتراضي 7)", MinValue: intPtr(1), MaxValue: intPtr(90)},
						clanOpt(false, "للمسؤولين: الكلان"),
					}},
				discord.ApplicationCommandOptionSubCommand{Name: "panel", Description: "لوحة تحكم الكلان: الإعدادات، الرتب والتقديمات",
					Options: []discord.ApplicationCommandOption{clanOpt(false, "للمسؤولين: الكلان")}},
				discord.ApplicationCommandOptionSubCommand{Name: "history", Description: "سجل أحداث الكلان",
					Options: []discord.ApplicationCommandOption{clanOpt(false, "للمسؤولين: الكلان")}},
			},
		},
		discord.SlashCommandCreate{
			Name:        "leaderboard",
			Description: "ترتيب الكلانات أو الأعضاء حسب التفاعل",
			Contexts:    guildOnly,
			Options: []discord.ApplicationCommandOption{
				discord.ApplicationCommandOptionString{Name: "type", Description: "نوع الترتيب", Choices: []discord.ApplicationCommandOptionChoiceString{
					{Name: "الكلانات", Value: "clans"},
					{Name: "الأعضاء", Value: "members"},
				}},
				periodOpt(),
				clanOpt(false, "ترتيب أعضاء كلان محدد"),
			},
		},
		discord.SlashCommandCreate{
			Name:        "profile",
			Description: "ملفك: الكلان، الرتبة والتفاعل",
			Contexts:    guildOnly,
			Options: []discord.ApplicationCommandOption{
				discord.ApplicationCommandOptionUser{Name: "user", Description: "العضو (الافتراضي: أنت)"},
			},
		},
		discord.SlashCommandCreate{
			Name:        "help",
			Description: "شرح أوامر بوت الكلانات",
			Contexts:    guildOnly,
		},
		discord.SlashCommandCreate{
			Name:                     "manage",
			Description:              "إدارة نظام الكلانات (للمسؤولين)",
			Contexts:                 guildOnly,
			DefaultMemberPermissions: omit.NewPtr(managePerm),
			Options: []discord.ApplicationCommandOption{
				discord.ApplicationCommandOptionSubCommand{Name: "setup", Description: "إعدادات النظام: الرومات، النقاط والحدود"},
				discord.ApplicationCommandOptionSubCommand{Name: "create", Description: "أنشئ كلان جديد",
					Options: []discord.ApplicationCommandOption{
						discord.ApplicationCommandOptionString{Name: "name", Description: "اسم الكلان", Required: true, MinLength: intPtr(2), MaxLength: intPtr(32)},
						discord.ApplicationCommandOptionString{Name: "tag", Description: "التاق المختصر (مثال: WLF)", Required: true, MinLength: intPtr(2), MaxLength: intPtr(6)},
						discord.ApplicationCommandOptionUser{Name: "leader", Description: "قائد الكلان", Required: true},
						discord.ApplicationCommandOptionString{Name: "color", Description: "لون الكلان HEX مثل #E67E22", MaxLength: intPtr(9)},
						discord.ApplicationCommandOptionBool{Name: "create_role", Description: "إنشاء رتبة ديسكورد للكلان تلقائياً (افتراضي: نعم)"},
						discord.ApplicationCommandOptionRole{Name: "role", Description: "أو اربط رتبة موجودة"},
						discord.ApplicationCommandOptionInt{Name: "max_members", Description: "الحد الأقصى للأعضاء", MinValue: intPtr(2), MaxValue: intPtr(500)},
					}},
				discord.ApplicationCommandOptionSubCommand{Name: "delete", Description: "احذف كلان",
					Options: []discord.ApplicationCommandOption{clanOpt(true, "الكلان")}},
				discord.ApplicationCommandOptionSubCommand{Name: "setleader", Description: "عيّن قائد لكلان",
					Options: []discord.ApplicationCommandOption{clanOpt(true, "الكلان"), userOpt("القائد الجديد")}},
				discord.ApplicationCommandOptionSubCommand{Name: "forceadd", Description: "أضف عضو لكلان مباشرة",
					Options: []discord.ApplicationCommandOption{clanOpt(true, "الكلان"), userOpt("العضو")}},
				discord.ApplicationCommandOptionSubCommand{Name: "forceremove", Description: "أخرج عضو من كلانه",
					Options: []discord.ApplicationCommandOption{userOpt("العضو")}},
				discord.ApplicationCommandOptionSubCommand{Name: "points", Description: "أضف أو اخصم نقاط من عضو",
					Options: []discord.ApplicationCommandOption{
						userOpt("العضو"),
						discord.ApplicationCommandOptionInt{Name: "amount", Description: "عدد النقاط (سالب للخصم)", Required: true, MinValue: intPtr(-100000), MaxValue: intPtr(100000)},
						discord.ApplicationCommandOptionString{Name: "reason", Description: "السبب", MaxLength: intPtr(200)},
					}},
				discord.ApplicationCommandOptionSubCommand{Name: "clanpoints", Description: "أضف أو اخصم نقاط من كلان (فعاليات، مخالفات)",
					Options: []discord.ApplicationCommandOption{
						clanOpt(true, "الكلان"),
						discord.ApplicationCommandOptionInt{Name: "amount", Description: "عدد النقاط (سالب للخصم)", Required: true, MinValue: intPtr(-100000), MaxValue: intPtr(100000)},
						discord.ApplicationCommandOptionString{Name: "reason", Description: "السبب", MaxLength: intPtr(200)},
					}},
				discord.ApplicationCommandOptionSubCommand{Name: "leaderboard", Description: "لوحة ترتيب تتحدث تلقائياً في روم",
					Options: []discord.ApplicationCommandOption{
						discord.ApplicationCommandOptionChannel{Name: "channel", Description: "الروم (اتركه فاضي لإيقاف اللوحة)",
							ChannelTypes: []discord.ChannelType{discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews}},
					}},
				discord.ApplicationCommandOptionSubCommand{Name: "applypanel", Description: "انشر لوحة التقديم على الكلانات في روم",
					Options: []discord.ApplicationCommandOption{
						discord.ApplicationCommandOptionChannel{Name: "channel", Description: "الروم", Required: true,
							ChannelTypes: []discord.ChannelType{discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews}},
					}},
			},
		},
	}
}
