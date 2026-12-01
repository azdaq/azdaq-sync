
DungeonsForeverProfDB = {
	["schemaVersion"] = 4,
	["prof"] = {
		["auctionScanner"] = {
		},
		["auctionFullScans"] = {
			["rules:1:forever:5:100:Horde"] = {
				["v"] = 4,
				["dv"] = 1,
				["c"] = true,
				["s"] = "client-auction-results",
				["ox"] = true,
				["method"] = "native-replicate-scan",
				["t"] = 1796112000,
				["completedAt"] = 1796112004,
				["mk"] = "rules:1:forever:5:100:Horde",
				["ob"] = "Player-4395-0A1B2C3D",
				["expected"] = 812,
				["received"] = 812,
				["items"] = {
					[14047] = {
						["p"] = 2612.333333333333,
						["q"] = 101,
						["dq"] = 100,
						["d"] = {
							{
								1430, -- [1]
								1, -- [2]
							}, -- [1]
							{
								2600.4, -- [1]
								60, -- [2]
							}, -- [2]
							{
								2600.6, -- [1]
								20, -- [2]
							}, -- [3]
							{
								2700, -- [1]
								20, -- [2]
							}, -- [4]
						},
					},
					[13468] = {
						["p"] = 851234.5,
						["q"] = 3,
						["d"] = {
							{
								851234.5, -- [1]
								2, -- [2]
							}, -- [1]
							{
								900000, -- [1]
								1, -- [2]
							}, -- [2]
						},
					},
					[12359] = {
						["q"] = 0,
						["failure"] = "incomplete",
					},
					[99999] = {
						["p"] = "broken",
						["q"] = 1,
					},
				},
				["ref"] = {
					[7078] = {
						["p"] = 45210,
						["q"] = 22,
					},
				},
			},
			["rules:1:forever:5:100:Alliance"] = {
				["v"] = 4,
				["c"] = true,
				["s"] = "client-auction-results",
				["ox"] = true,
				["t"] = 1796110200,
				["completedAt"] = 1796110200,
				["mk"] = "rules:1:forever:5:100:Alliance",
				["ob"] = "Player-4395-0A1B2C3D",
				["expected"] = 1,
				["received"] = 1,
				["items"] = {
					[14047] = {
						["p"] = 2500,
						["q"] = 50,
						["d"] = {
							{
								2500, -- [1]
								50, -- [2]
							}, -- [1]
						},
					},
				},
			},
			["rules:1:forever:5:100:Horde-old"] = {
				["v"] = 3,
				["t"] = 1,
			},
		},
	},
}
