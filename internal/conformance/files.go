// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package conformance

// Groups of files.
const (
	// subset is the group of files that any user might play.
	subset = "subset"
	// uncommon is the group of valid files that are rare.
	uncommon = "uncommon"
	// faulty is the group of files with wrong or missing metadata or a forbidden block size.
	faulty = "faulty"
)

// Files lists every file of the testbench, group by group in the order of their names.
var Files = []File{
	{
		Group: subset, Name: "01 - blocksize 4096.flac",
		SHA256: "02c7e60ae7788c2cb6898a0a46985d759f1e62482ddd965a374dfd09a2a8390f", Audio: nil,
	},
	{
		Group: subset, Name: "02 - blocksize 4608.flac",
		SHA256: "f4e97914fb9a8cd95b9be90c9970f6d553d76ded55a7a443dbd0d5dfa7bd2819", Audio: nil,
	},
	{
		Group: subset, Name: "03 - blocksize 16.flac",
		SHA256: "164d0747e8c4855407990182b784fcd7475da228bf20a6cff67e947c683959b3", Audio: nil,
	},
	{
		Group: subset, Name: "04 - blocksize 192.flac",
		SHA256: "0f9f7e2fc262e16e8cd92de3e8869d13197a5e9c3ef7239f8ee749cbd2689980", Audio: nil,
	},
	{
		Group: subset, Name: "05 - blocksize 254.flac",
		SHA256: "8965c9616f769573d3bf8ef5b92ee5a2827e797c098a9436a5e3366feb9c9ae2", Audio: nil,
	},
	{
		Group: subset, Name: "06 - blocksize 512.flac",
		SHA256: "ba705cc365abf5b8bd6b4d4392a2668ae395844f82d04e74be3e19b60cb03260", Audio: nil,
	},
	{
		Group: subset, Name: "07 - blocksize 725.flac",
		SHA256: "ffc15a2ead7a6651e2cd36fa886edcffffc32e831077dce852fb7df6f131d2b3", Audio: nil,
	},
	{
		Group: subset, Name: "08 - blocksize 1000.flac",
		SHA256: "fa189c885be140510348f18899fe151a903f0199d502982ecc7863cb85810ba6", Audio: nil,
	},
	{
		Group: subset, Name: "09 - blocksize 1937.flac",
		SHA256: "8786ea66bf5d0083fcf760b874216ac566d0b2688ba58e5711f46525841a0028", Audio: nil,
	},
	{
		Group: subset, Name: "10 - blocksize 2304.flac",
		SHA256: "8ec67465e9041373a67f2440220825ba9d7706789584bffbbb3f109424df25ee", Audio: nil,
	},
	{
		Group: subset, Name: "11 - partition order 8.flac",
		SHA256: "07596315fc9b297702984deab49041f4695e1482ec3e1d081888d1bf13198e53", Audio: nil,
	},
	{
		Group: subset, Name: "12 - qlp precision 15 bit.flac",
		SHA256: "d33731350269929542c6e0a788c1b9a27eb91dcb3a20f5f960b8569be012c6fa", Audio: nil,
	},
	{
		Group: subset, Name: "13 - qlp precision 2 bit.flac",
		SHA256: "b60e113a6a3b97d7a3c48be90913ced8c85f1ee332c6c5dd5a79b46cdc38108a", Audio: nil,
	},
	{
		Group: subset, Name: "14 - wasted bits.flac",
		SHA256: "58fa05681bd646168ea2a19bc9a6f4ee9d6de295fd832c1f70da1bdbf32d74cb", Audio: nil,
	},
	{
		Group: subset, Name: "15 - only verbatim subframes.flac",
		SHA256: "80459f8ad5a9c7edf081a10f9269c55c29136749021e5a55483bc173aaaa82b0", Audio: nil,
	},
	{
		Group: subset, Name: "16 - partition order 8 containing escaped partitions.flac",
		SHA256: "5562cff546a1b0d93cea31c0c375c5df65658311de1fc3d322d14b8a2c5ac930", Audio: nil,
	},
	{
		Group: subset, Name: "17 - all fixed orders.flac",
		SHA256: "d6f082cbbbcb03015f861b8fa30cf16708a62b85520905a126da28db29645feb", Audio: nil,
	},
	{
		Group: subset, Name: "18 - precision search.flac",
		SHA256: "562dd053a92a83bf64baf90ae5f9b3d0af58121c5534b3c05353d77b2ff25aaa", Audio: nil,
	},
	{
		Group: subset, Name: "19 - samplerate 35467Hz.flac",
		SHA256: "72ee52c82ee46eea28d659392ce75557e66df1051563fde1936d3e5a8fd8d2c2", Audio: nil,
	},
	{
		Group: subset, Name: "20 - samplerate 39kHz.flac",
		SHA256: "9c87394f650fda9d08bc6b4a7c56a4fd56dcac3531913aa536e7d4d576580ee0", Audio: nil,
	},
	{
		Group: subset, Name: "21 - samplerate 22050Hz.flac",
		SHA256: "a808ffa5c3cb99c7bc8268141f2d01fb7ccb4c3ced617fd7909f578fb9363f88", Audio: nil,
	},
	{
		Group: subset, Name: "22 - 12 bit per sample.flac",
		SHA256: "d9c385129c4253da4c0de34ed5b163b404523aa971773277b8b74ef92f7d4f44", Audio: nil,
	},
	{
		Group: subset, Name: "23 - 8 bit per sample.flac",
		SHA256: "d72ad54e1d0ebe5d65b1b1addd13ee873d38c58cb3357774a1943ced2d984cf9", Audio: nil,
	},
	{
		Group: subset, Name: "24 - variable blocksize file created with flake revision 264.flac",
		SHA256: "c6664710c935e4d862ab04f146ddd7f6df9e2278b651c17a432934e61488eaf7", Audio: nil,
	},
	{
		Group:  subset,
		Name:   "25 - variable blocksize file created with flake revision 264, modified to create smaller blocks.flac",
		SHA256: "df5658969201d6867a1cc64d69e30a8ec833b53f7239345eda7eefff1a4a2ad8", Audio: nil,
	},
	{
		Group: subset, Name: "26 - variable blocksize file created with CUETools.Flake 2.1.6.flac",
		SHA256: "355ddbac0f596623f805c3d3ff8cf4ba25d3a13c9d61e63719a8d02ebb647c19", Audio: nil,
	},
	{
		Group: subset, Name: "27 - old format variable blocksize file created with Flake 0.11.flac",
		SHA256: "21b486a42dbf64c043d57dcd5a038163dc77f5eec398312d994643617ec3c5b6", Audio: nil,
	},
	{
		Group: subset, Name: "28 - high resolution audio, default settings.flac",
		SHA256: "62322a5c7821081bae99cc1a3f398f177a17cf9312131a5fbcfcc2ee38539346", Audio: nil,
	},
	{
		Group: subset, Name: "29 - high resolution audio, blocksize 16384.flac",
		SHA256: "7551605d8a90a7e74e788b31273493ce5e24059d839b1d44dbad89cf9fb132a5", Audio: nil,
	},
	{
		Group: subset, Name: "30 - high resolution audio, blocksize 13456.flac",
		SHA256: "d2e6b73cc0888419d709a03c317f59dfb8d48fcdc29e73fb0c099d5de7d512be", Audio: nil,
	},
	{
		Group: subset, Name: "31 - high resolution audio, using only 32nd order predictors.flac",
		SHA256: "caf84fbf740a98e3371a58df03422722a7d6058289b11a291f0b39103ea20133", Audio: nil,
	},
	{
		Group: subset, Name: "32 - high resolution audio, partition order 8 containing escaped partitions.flac",
		SHA256: "479474ac6a101725976aa9a4e94580040d650779da41db2981be03aa41ef7fdd", Audio: nil,
	},
	{
		Group: subset, Name: "33 - samplerate 192kHz.flac",
		SHA256: "4833aafc6a7d652bac05de6d304d3e63cc419a731df995b146d91294062bbcd0", Audio: nil,
	},
	{
		Group: subset, Name: "34 - samplerate 192kHz, using only 32nd order predictors.flac",
		SHA256: "b32a7e21114034610fea4d43610980111dc9c40faa315a3111196102a7bac36e", Audio: nil,
	},
	{
		Group: subset, Name: "35 - samplerate 134560Hz.flac",
		SHA256: "ffe10b26321fdc1a1be31cfd7034a4f98b1c0cb3e32e9c1cc129b7ff4a259177", Audio: nil,
	},
	{
		Group: subset, Name: "36 - samplerate 384kHz.flac",
		SHA256: "63fc6b1ae16fc0285f7053f49ce967087f6a041630ee105d3d67fd8d34e45b7c", Audio: nil,
	},
	{
		Group: subset, Name: "37 - 20 bit per sample.flac",
		SHA256: "8d8c0526b7823099974a348a6ae80eff9c7eeb4be4e3da270e8e2e9e45d74b3c", Audio: nil,
	},
	{
		Group: subset, Name: "38 - 3 channels (3.0).flac",
		SHA256: "44d14d0efa374049fd9f56aaee3a068a30045e62a571df574c7b824ae596a3cf", Audio: nil,
	},
	{
		Group: subset, Name: "39 - 4 channels (4.0).flac",
		SHA256: "ac670ce52561023dca32f7bd20fbe94c1e1459f06188cd0f870801ea5fb23cee", Audio: nil,
	},
	{
		Group: subset, Name: "40 - 5 channels (5.0).flac",
		SHA256: "bf616e933caab9b7a5da64f9527390f83f208134d327c72a16225c0779ba0da0", Audio: nil,
	},
	{
		Group: subset, Name: "41 - 6 channels (5.1).flac",
		SHA256: "c12650fda54a384abf017d4b931491de043eaa7a815ae74c7a9b49d4087d6193", Audio: nil,
	},
	{
		Group: subset, Name: "42 - 7 channels (6.1).flac",
		SHA256: "07a5d7fc8c4dd74c634b2f0e912a063496f67dd2ba9fbe14f7b5fa37fee8f638", Audio: nil,
	},
	{
		Group: subset, Name: "43 - 8 channels (7.1).flac",
		SHA256: "9c39ff436f316b3a8e72200c8f38af2d9ef15418c25be555aa621d0c793a6254", Audio: nil,
	},
	{
		Group: subset, Name: "44 - 8-channel surround, 192kHz, 24 bit, using only 32nd order predictors.flac",
		SHA256: "1a0e8c17392ae03b2cb04e8c82fcc1f924580fdc978884101faa3e9cf7ed9197", Audio: nil,
	},
	{
		Group: subset, Name: "45 - no total number of samples set.flac",
		SHA256: "336a18eb7a78f7fc0ab34980348e2895bc3f82db440a2430d9f92e996f889f9a", Audio: nil,
	},
	{
		Group: subset, Name: "46 - no min-max framesize set.flac",
		SHA256: "9dc39732ce17815832790901b768bb50cd5ff0cd21b28a123c1cabc16ed776cc", Audio: nil,
	},
	{
		Group: subset, Name: "47 - only STREAMINFO.flac",
		SHA256: "9a62c79f634849e74cb2183f9e3a9bd284f51e2591c553008d3e6449967eef85", Audio: nil,
	},
	{
		Group: subset, Name: "48 - Extremely large SEEKTABLE.flac",
		SHA256: "4417aca6b5f90971c50c28766d2f32b3acaa7f9f9667bd313336242dae8b2531", Audio: nil,
	},
	{
		Group: subset, Name: "49 - Extremely large PADDING.flac",
		SHA256: "7bc44fa2754536279fde4f8fb31d824f43b8d0b3f93d27d055d209682914f20e", Audio: nil,
	},
	{
		Group: subset, Name: "50 - Extremely large PICTURE.flac",
		SHA256: "1f04f237d74836104993a8072d4223e84a5d3bd76fbc44555c221c7e69a23594", Audio: nil,
	},
	{
		Group: subset, Name: "51 - Extremely large VORBISCOMMENT.flac",
		SHA256: "033160e8124ed287b0b5d615c94ac4139477e47d6e4059b1c19b7141566f5ef9", Audio: nil,
	},
	{
		Group: subset, Name: "52 - Extremely large APPLICATION.flac",
		SHA256: "0e45a4f8dbef15cbebdd8dfe690d8ae60e0c6abb596db1270a9161b62a7a3f1c", Audio: nil,
	},
	{
		Group: subset, Name: "53 - CUESHEET with very many indexes.flac",
		SHA256: "513fad18578f3225fae5de1bda8f700415be6fd8aa1e7af533b5eb796ed2d461", Audio: nil,
	},
	{
		Group: subset, Name: "54 - 1000x repeating VORBISCOMMENT.flac",
		SHA256: "b68dc6644784fac35aa07581be8603a360d1697e07a2265d7eb24001936fd247", Audio: nil,
	},
	{
		Group: subset, Name: "55 - file 48-53 combined.flac",
		SHA256: "a756b460df79b7cc492223f80cda570e4511f2024e5fa0c4d505ba51b86191f6", Audio: nil,
	},
	{
		Group: subset, Name: "56 - JPG PICTURE.flac",
		SHA256: "5cebe7a3710cf8924bd2913854e9ca60b4cd53cfee5a3af0c3c73fddc1888963", Audio: nil,
	},
	{
		Group: subset, Name: "57 - PNG PICTURE.flac",
		SHA256: "c6abff7f8bb63c2821bd21dd9052c543f10ba0be878e83cb419c248f14f72697", Audio: nil,
	},
	{
		Group: subset, Name: "58 - GIF PICTURE.flac",
		SHA256: "7c2b1a963a665847167a7275f9924f65baeb85c21726c218f61bf3f803f301c8", Audio: nil,
	},
	{
		Group: subset, Name: "59 - AVIF PICTURE.flac",
		SHA256: "7395d02bf8d9533dc554cce02dee9de98c77f8731a45f62d0a243bd0d6f9a45c", Audio: nil,
	},
	{
		Group: subset, Name: "60 - mono audio.flac",
		SHA256: "20539fbbd6ae28cea2b2182a4c60c6c70cbb710a136199fc83200c4e5fa00b1c", Audio: nil,
	},
	{
		Group: subset, Name: "61 - predictor overflow check, 16-bit.flac",
		SHA256: "9b15791a8b8ca14a6b9a2374ecf7c34be25bc7b9e64fa600eb5f7608194b0b61", Audio: nil,
	},
	{
		Group: subset, Name: "62 - predictor overflow check, 20-bit.flac",
		SHA256: "a6b3904e8bcce7a93ad529f9b07e64d06d6647ea7a775ba91490dbacc3c771b7", Audio: nil,
	},
	{
		Group: subset, Name: "63 - predictor overflow check, 24-bit.flac",
		SHA256: "d5e072373f2d9e80ca2e49b7dd349ebd4340929143d7e5f2c154a97f04755c38", Audio: nil,
	},
	{
		Group: subset, Name: "64 - rice partitions with escape code zero.flac",
		SHA256: "3ad0bf2e9b9c78cd04deb0a8e133f5d088db051e42cbf3ffb15e1b528f009ca6", Audio: nil,
	},
	{
		Group: uncommon, Name: "01 - changing samplerate.flac",
		SHA256: "9fa8f7c57186be8708f42620885a71d4c4871767ff55cfe063eb1cf3bad8d0a5",
		Audio: []string{
			"c083679b7eeed82f0557702e2541b1b4",
			"5ecc751eb03f61c37ee5360d7261446c",
			"757b78a74e6a93c54edd3fa143f0d9e1",
			"fff91579582be71e6a746e1f12490451",
		},
	},
	{
		Group: uncommon, Name: "02 - increasing number of channels.flac",
		SHA256: "fe70d5e324bea56e9569d4ff9d4b6fa9c33d3f763e7fec5b1f27904e648a0482",
		Audio: []string{
			"a00761202f3d16acc5295c9687a7cdbb",
			"c1d77d0de89ad21f1213107557061dd6",
			"cc2d0121ccd90029522fd5aabbbf1d38",
		},
	},
	{
		Group: uncommon, Name: "03 - decreasing number of channels.flac",
		SHA256: "8e3c451d835cd9a0ef8914e027cf93c98985bd1bb4d7eea59deb15996b97be3b",
		Audio: []string{
			"2e718850a2ae17abbbb680d3431e9978",
			"2b9f2df42f16775a0e7e37242cd4d396",
			"4f6eb9024a74a02e610d66f54ae4928b",
		},
	},
	{
		Group: uncommon, Name: "04 - changing bitdepth.flac",
		SHA256: "f614382d8bd33b881668f2384dff03478ec2f863cb7069c42120cf8586c145b7",
		Audio: []string{
			"6eadea83567316726e32e85ba2d44e62",
			"767039fe45e876d02847ffc6821b4325",
			"03af75cffa3ba0ef4a8232b8e2ef17f1",
		},
	},
	{
		Group: uncommon, Name: "05 - 32bps audio.flac",
		SHA256: "de71cbd81f0be1743fc8264f159a521dfc1d92a5e2056c30a64d66001e055eec", Audio: nil,
	},
	{
		Group: uncommon, Name: "06 - samplerate 768kHz.flac",
		SHA256: "3e773546d57f7aa7d126a225f8db152a34196725b71ffb76bf2fe05bad6fbb9f", Audio: nil,
	},
	{
		Group: uncommon, Name: "07 - 15 bit per sample.flac",
		SHA256: "7defaacc8d1bcd3201081d7054de5df1665d17f79851c35b3c6360401d30aa71", Audio: nil,
	},
	{
		Group: uncommon, Name: "08 - blocksize 65535.flac",
		SHA256: "2c0825fc761db080dbfdc11ea2d2b02ee414c9ed83c6240ffbac62db22d08714", Audio: nil,
	},
	{
		Group: uncommon, Name: "09 - Rice partition order 15.flac",
		SHA256: "33ee6f02cc9d930dd421e02b716bc2d9d520c3facdf98030eb09c303227f8626", Audio: nil,
	},
	{
		Group: uncommon, Name: "10 - file starting at frame header.flac",
		SHA256: "d95f63e8101320f5ac7ffe249bc429a209eb0e10996a987301eaa63386a8faa1",
		Audio: []string{
			"90edc1bf846f6e28e84f7ec4b63edec9",
		},
	},
	{
		Group: uncommon, Name: "11 - file starting with unparsable data.flac",
		SHA256: "40c58b833fb07f0de41259d83cde78211e3faaf9e5f844aed43fa52c18435d2f",
		Audio: []string{
			"6c1357741fe9a0714d5c392dee60a43a",
		},
	},
	{
		Group: faulty, Name: "01 - wrong max blocksize.flac",
		SHA256: "7abd0c6062b33949cc646bc887b5267d698ec8aff9cd8d8c2f270d40b7b63615", Audio: nil,
	},
	{
		Group: faulty, Name: "02 - wrong maximum framesize.flac",
		SHA256: "1e7f0cb5e19b984d549beea65a9f074cc7693ff594e6ae4685bca43b48dc3143", Audio: nil,
	},
	{
		Group: faulty, Name: "03 - wrong bit depth.flac",
		SHA256: "6d3258785ae23fe90958a7bd8eab8443d07d28f456b5d49b908772fa2f803a22", Audio: nil,
	},
	{
		Group: faulty, Name: "04 - wrong number of channels.flac",
		SHA256: "5410a65f762a6c97a2f8c51fb0354bbde564f35d07ef95fee60e8a715d110efc", Audio: nil,
	},
	{
		Group: faulty, Name: "05 - wrong total number of samples.flac",
		SHA256: "92f98457511f2f9413445f2fb3e236ae92eab86c38e0082dfbe9dd96d01ba92c", Audio: nil,
	},
	{
		Group: faulty, Name: "06 - missing streaminfo metadata block.flac",
		SHA256: "53aed5e7fde7a652b82ba06a8382b2612b02ebbde7b0d2016276644d17cc76cd",
		Audio: []string{
			"fc44f130c69219141bf2eb76fb79f96d",
		},
	},
	{
		Group: faulty, Name: "07 - other metadata blocks preceding streaminfo metadata block.flac",
		SHA256: "6d46725991ba5da477187fde7709ea201c399d00027257c365d7301226d851ea", Audio: nil,
	},
	{
		Group: faulty, Name: "08 - blocksize 65536.flac",
		SHA256: "f6e3b6b72e86f259fcdafc50486b8bf9d4d85b193e18e6e4aa63a6e1ca9e7928", Audio: nil,
	},
	{
		Group: faulty, Name: "09 - blocksize 1.flac",
		SHA256: "4a1e703e9ac7dc67ac82dc74087ba1d62a0f13e89d11e020e01e26306a0102af", Audio: nil,
	},
	{
		Group: faulty, Name: "10 - invalid vorbis comment metadata block.flac",
		SHA256: "c79b0514a61634035a5653c5493797bbd1fcc78982116e4d429630e9e462d29b", Audio: nil,
	},
	{
		Group: faulty, Name: "11 - incorrect metadata block length.flac",
		SHA256: "3732151ba8c4e66a785165aa75a444aad814c16807ddc97b793811376acacfd6", Audio: nil,
	},
}
