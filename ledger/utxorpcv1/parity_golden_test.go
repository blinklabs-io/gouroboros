// Copyright 2026 Blink Labs Software
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package utxorpcv1_test

// SHA-256 of the deterministic encoding of each legacy ledger/utxorpcv1
// conversion, recorded before the conversions moved into the ledger types.
var legacyParityGolden = map[string]string{
	"block/dijkstra-leios":            "faa81e8cc3f8a0ef012eb74e5cec002a25fd85685ade30a6396e8a9389a2353d",
	"block/dijkstra-plain":            "277aa5c053bec538e97b480e85706b2d902343a592b2fe049bc63d48c27db52d",
	"output/plain":                    "a8e841ee8273c7767942d38456ade6a6f600db8417a30d3aa268a8eb4b414b84",
	"output/script-ref":               "0ffb0735465ee9c5b88392984c17f478417e4b1a8fbc734b1e624766922b3d10",
	"pparams/conway":                  "4c1f3183410cb907b4dfaa7afcff1d1c21e93ddfc968d532862431ea2180a876",
	"pparams/dijkstra":                "d18b23012673a4f04ea6f4decc3506dc0905b12bb665d1494249c1d7baa155c2",
	"pparams/dijkstra-conway-only":    "f34c470ccf8130c474a961af46f27de5562ac484166e37cf4700aadbe51d6007",
	"tx/conway":                       "894260745b827ff610e88fea14ce44ab5ef12dd0d7c939450aca2857107446f5",
	"tx/dijkstra":                     "4ee8392d27440ff748078b1be77e6552e2ee04d876a21b524b6d47fe89f7f269",
	"tx/dijkstra-conway-param-change": "04f8090cbc922ae2793bfa934bfe29067d23a84fdcd7d1ce4db494e0295dead1",
	"tx/dijkstra-fields":              "4e4d61a4396816d7b16c76f2eeb40ff81da5572e8b7b411c6b75110c3e9121cd",
	"tx/dijkstra-param-change":        "1fe37cd6842496aa1cd929fba94795a69aa5917143b38ded4deba81a0fa29f09",
	"tx/dijkstra-value":               "4ee8392d27440ff748078b1be77e6552e2ee04d876a21b524b6d47fe89f7f269",
}
